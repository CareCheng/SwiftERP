package launcher

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
	"swifterp/internal/dbupgrade"
	"swifterp/internal/release"
	"swifterp/internal/serverconfig"
)

type Options struct {
	State, Seed, Config, ImportDB string
	ServeArgs                     []string
	PublicKey                     string
}

type releaseFeed interface {
	Latest(context.Context, string) (release.Info, error)
	Manifest(context.Context, string) (release.Manifest, error)
	Download(context.Context, release.Manifest, string, string) error
}

type proposal struct {
	ID      string             `json:"id,omitempty"`
	Current string             `json:"current"`
	Latest  string             `json:"latest"`
	Notes   string             `json:"notes"`
	Route   []release.Identity `json:"route"`
	Problem string             `json:"problem,omitempty"`
	stops   []release.Manifest
	until   time.Time
}

type child struct {
	token  string
	stdin  io.WriteCloser
	cmd    *exec.Cmd
	exited chan struct{}
	ready  chan release.Identity
	enable chan struct{}
	err    error
}

type supervisor struct {
	Options
	root, platform, address string
	db                      *sql.DB
	feed                    releaseFeed
	jobs                    chan proposal
	mu                      sync.Mutex
	current                 *child
	state                   state
	cached                  map[string]proposal
}

func Run(ctx context.Context, options Options) error {
	var feed releaseFeed
	if options.PublicKey != "" {
		key, err := release.ParseKey(options.PublicKey)
		if err != nil {
			return err
		}
		feed = release.NewFeed(key)
	}
	return run(ctx, options, feed)
}

func run(ctx context.Context, options Options, feed releaseFeed) error {
	root, err := filepath.Abs(options.State)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(root, 0700); err == nil {
		if err := serverconfig.MakePrivate(root, true); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	if options.Config == "" {
		options.Config = filepath.Join(root, "server.json")
	}
	options.Config, err = filepath.Abs(options.Config)
	if err != nil {
		return err
	}
	if options.ImportDB != "" {
		options.ImportDB, err = filepath.Abs(options.ImportDB)
		if err != nil {
			return err
		}
	}
	if err := validateArgs(options.ServeArgs); err != nil {
		return err
	}
	owner, err := dbupgrade.Open(filepath.Join(root, "owner.sqlite"), "rwc")
	if err != nil {
		return err
	}
	defer owner.Close()
	lock, err := owner.BeginTx(context.Background(), nil)
	if err != nil {
		return fmt.Errorf("运行目录已被其他启动器占用: %w", err)
	}
	defer lock.Rollback()
	db, err := dbupgrade.Open(filepath.Join(root, "updates.sqlite"), "rwc")
	if err != nil {
		return err
	}
	defer db.Close()
	saved, err := loadState(ctx, db)
	if err != nil {
		return err
	}
	s := &supervisor{Options: options, root: root, platform: platform, db: db, state: saved,
		feed: feed, jobs: make(chan proposal, 1), cached: make(map[string]proposal)}
	if saved.Active.Directory == "" {
		entries, err := os.ReadDir(s.root)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), "generation-") {
				return errors.New("运行目录已有程序与数据库，更新状态记录缺失，请先从备份恢复状态")
			}
		}
		saved.Active, err = s.seed(ctx)
		if err != nil {
			return err
		}
		saved.Status = Status{State: "initializing", Version: saved.Active.Version}
		if err := s.checkpoint(saved); err != nil {
			return err
		}
	}
	if saved.Status.State != "initializing" {
		if err := s.requireActive(saved.Active); err != nil {
			return err
		}
		s.prune(saved)
	}
	switch saved.Status.State {
	case "preparing", "maintenance":
		saved.Status = Status{State: "interrupted", Version: saved.Active.Version, Target: saved.Status.Target,
			Message: "上次更新中断，服务已从最近验证的版本启动。"}
	case "", "initializing":
		saved.Status = Status{State: "idle", Version: saved.Active.Version}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.address = "http://" + listener.Addr().String()
	server := &http.Server{Handler: http.HandlerFunc(s.control), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second}
	defer server.Close()
	go server.Serve(listener)
	p, err := s.start(ctx, saved.Active)
	if err != nil {
		return err
	}
	defer func() { s.stop(s.current) }()
	if err := s.checkpoint(saved); err != nil {
		return err
	}
	close(p.enable)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-p.exited:
			return fmt.Errorf("SwiftERP %s 已退出: %v", s.state.Active.Version, p.err)
		case plan := <-s.jobs:
			p, err = s.install(ctx, p, plan)
			if err != nil {
				return err
			}
		}
	}
}

func validateArgs(args []string) error {
	for _, arg := range args {
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "config", "db", "web":
			return fmt.Errorf("请使用启动器的部署配置管理 %s", name)
		}
	}
	return nil
}

func (s *supervisor) seed(ctx context.Context) (_ generation, failure error) {
	seed := s.Seed
	if seed == "" {
		self, err := os.Executable()
		if err != nil {
			return generation{}, err
		}
		seed = filepath.Join(filepath.Dir(self), release.Executable("swifterp", s.platform))
	}
	identity, err := describe(ctx, seed)
	if err != nil {
		return generation{}, err
	}
	g, err := s.newGeneration(identity)
	if err != nil {
		return g, err
	}
	defer func() {
		if failure != nil {
			os.RemoveAll(filepath.Join(s.root, g.Directory))
		}
	}()
	if err := copyFile(seed, s.executable(g), true); err != nil {
		return g, err
	}
	config, err := serverconfig.Open(s.Config)
	if err != nil {
		return g, err
	}
	source := s.ImportDB
	if source == "" {
		source = config.Config().Database
		if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			return g, nil
		}
	}
	if err := s.snapshot(ctx, source, s.database(g)); err != nil {
		return g, err
	}
	return g, s.migrate(ctx, g, identity.Schema)
}

func (s *supervisor) requireActive(g generation) error {
	for _, path := range []string{s.executable(g), s.database(g)} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("已启用版本的运行文件缺失，请恢复原部署状态: %s", path)
		}
	}
	return nil
}

func describe(ctx context.Context, executable string) (release.Identity, error) {
	var info release.Identity
	output, err := exec.CommandContext(ctx, executable, "describe").Output()
	if err != nil {
		return info, fmt.Errorf("读取服务端版本: %w", err)
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return info, err
	}
	if info.Schema < 1 || (info.Version != "dev" && !release.ValidTag(info.Version)) {
		return info, errors.New("服务端版本声明无效")
	}
	return info, nil
}

func (s *supervisor) migrate(ctx context.Context, g generation, from int) error {
	check, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	output, err := exec.CommandContext(check, s.executable(g), "migrate",
		"-db", s.database(g), "-from", strconv.Itoa(from)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("运行 %s 的数据库迁移: %w %s", g.Version, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (s *supervisor) start(ctx context.Context, g generation) (*child, error) {
	p := &child{token: rand.Text(), ready: make(chan release.Identity, 1), enable: make(chan struct{}), exited: make(chan struct{})}
	args := []string{"serve", "-config", s.Config, "-db", s.database(g)}
	p.cmd = exec.Command(s.executable(g), append(args, s.ServeArgs...)...)
	p.cmd.Env = append(os.Environ(), addressEnv+"="+s.address, tokenEnv+"="+p.token)
	p.cmd.Stdout, p.cmd.Stderr = os.Stdout, os.Stderr
	var err error
	p.stdin, err = p.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := p.cmd.Start(); err != nil {
		p.stdin.Close()
		return nil, err
	}
	s.mu.Lock()
	s.current = p
	s.mu.Unlock()
	go func() {
		p.err = p.cmd.Wait()
		close(p.exited)
	}()
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case <-deadline.C:
		err = errors.New("服务端启动验证超时")
	case <-p.exited:
		err = fmt.Errorf("服务端未通过启动验证: %v", p.err)
	case info := <-p.ready:
		if info == g.Identity {
			return p, nil
		}
		err = errors.New("实际服务端版本与升级计划不符")
	}
	s.stop(p)
	return nil, err
}

func (s *supervisor) stop(p *child) {
	if p == nil {
		return
	}
	p.stdin.Close()
	timer := time.NewTimer(35 * time.Second)
	defer timer.Stop()
	select {
	case <-p.exited:
	case <-timer.C:
		p.cmd.Process.Kill()
		<-p.exited
	}
}

func (s *supervisor) checkpoint(value state) error {
	if runtime.GOOS != "windows" {
		for _, path := range []string{s.file(value.Active, ""), s.root} {
			dir, err := os.Open(path)
			if err != nil {
				return err
			}
			if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
				return err
			}
		}
	}
	return s.persist(value)
}

func (s *supervisor) persist(value state) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := saveState(s.db, value); err != nil {
		return err
	}
	s.state = value
	return nil
}

func (s *supervisor) control(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p, saved := s.current, s.state
	s.mu.Unlock()
	if p == nil || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+p.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	write := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(value)
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/ready":
		var info release.Identity
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&info); err != nil {
			write(400, map[string]string{"error": "服务就绪信息无效"})
			return
		}
		s.mu.Lock()
		if s.current != p {
			s.mu.Unlock()
			return
		}
		select {
		case p.ready <- info:
		default:
		}
		s.mu.Unlock()
		select {
		case <-p.enable:
			w.WriteHeader(204)
		case <-p.exited:
			write(503, map[string]string{"error": "服务已停止"})
		case <-r.Context().Done():
		}
	case r.Method == "GET" && r.URL.Path == "/status":
		write(200, struct {
			Status
			Available bool `json:"available"`
		}{saved.Status, s.feed != nil && release.ValidTag(saved.Active.Version)})
	case r.Method == "POST" && r.URL.Path == "/check":
		var input struct{ Channel string }
		if !release.ValidTag(saved.Active.Version) {
			write(409, map[string]string{"error": "此构建没有可比较的官方版本号"})
			return
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil ||
			(input.Channel != "stable" && input.Channel != "rc") {
			write(400, map[string]string{"error": "更新渠道无效"})
			return
		}
		check, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		plan, err := s.check(check, saved.Active.Identity, input.Channel)
		if err != nil {
			log.Printf("检查更新: %v", err)
			write(502, map[string]string{"error": "暂时无法读取官方更新源"})
			return
		}
		write(200, plan)
	case r.Method == "POST" && r.URL.Path == "/start":
		var input struct{ ID string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil {
			write(400, map[string]string{"error": "更新计划无效"})
			return
		}
		if err := s.queue(input.ID); err != nil {
			write(409, map[string]string{"error": err.Error()})
			return
		}
		write(202, map[string]string{"state": "preparing"})
	default:
		http.NotFound(w, r)
	}
}

func (s *supervisor) check(ctx context.Context, current release.Identity, channel string) (proposal, error) {
	s.mu.Lock()
	cached := s.cached[channel]
	s.mu.Unlock()
	if cached.Current == current.Version && time.Now().Before(cached.until) {
		return cached, nil
	}
	feed := s.feed
	if feed == nil {
		feed = release.NewFeed(nil)
	}
	latest, err := feed.Latest(ctx, channel)
	if err != nil {
		return proposal{}, err
	}
	plan := proposal{Current: current.Version, Latest: latest.Tag, Notes: latest.Notes,
		Route: []release.Identity{}, until: time.Now().Add(10 * time.Minute)}
	if latest.Draft || !release.ValidTag(latest.Tag) || (channel == "stable" && (latest.RC || semver.Prerelease(latest.Tag) != "")) {
		return plan, errors.New("官方渠道的发行标签无效")
	}
	if semver.Compare(latest.Tag, current.Version) > 0 && s.feed != nil {
		stops, err := release.Route(ctx, current, latest.Tag, s.platform, s.feed.Manifest)
		if err != nil {
			plan.Problem = err.Error()
		} else {
			plan.ID, plan.stops = rand.Text(), stops
			for _, stop := range stops {
				plan.Route = append(plan.Route, stop.Identity)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if notes := []rune(plan.Notes); len(notes) > 8192 {
		plan.Notes = string(notes[:8192])
	}
	s.cached[channel] = plan
	return plan, nil
}

func (s *supervisor) queue(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Status.State == "preparing" || s.state.Status.State == "maintenance" {
		return errors.New("已有服务端更新正在执行")
	}
	for _, plan := range s.cached {
		if id == "" || plan.ID != id || plan.Current != s.state.Active.Version || time.Now().After(plan.until) {
			continue
		}
		value := s.state
		value.Status = Status{State: "preparing", Version: value.Active.Version, Target: plan.Latest, Total: len(plan.stops)}
		if err := saveState(s.db, value); err != nil {
			return err
		}
		s.state = value
		s.jobs <- plan
		return nil
	}
	return errors.New("更新计划已失效，请重新检查")
}
