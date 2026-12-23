package launcher

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"swifterp/internal/serverconfig"
)

func (s *supervisor) install(ctx context.Context, p *child, plan proposal) (*child, error) {
	s.mu.Lock()
	value := s.state
	s.mu.Unlock()

	var staged []generation
	defer func() { s.prune(value) }()
	fail := func(cause error, restart bool) (*child, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Printf("更新 %s 失败: %v", plan.Latest, cause)
		value.Status.State = "failed"
		value.Status.Version = value.Active.Version
		value.Status.Message = "更新暂停，服务使用最近通过验证的版本。详情见启动器日志。"
		if err := s.persist(value); err != nil {
			return p, errors.Join(cause, err)
		}
		if restart {
			next, err := s.start(ctx, value.Active)
			if err != nil {
				return nil, errors.Join(cause, err)
			}
			close(next.enable)
			return next, nil
		}
		return p, nil
	}

	for _, next := range plan.stops {
		g, err := s.newGeneration(next.Identity)
		if err != nil {
			return fail(err, false)
		}
		staged = append(staged, g)
		if err := s.feed.Download(ctx, next, s.platform, s.executable(g)); err != nil {
			return fail(err, false)
		}
		check, cancel := context.WithTimeout(ctx, 30*time.Second)
		info, err := describe(check, s.executable(g))
		cancel()
		if err != nil || info != next.Identity {
			return fail(errors.Join(err, fmt.Errorf("更新包未声明预期版本 %s", next.Version)), false)
		}
	}
	value.Status.State = "maintenance"
	value.Backup = value.Active
	if err := s.persist(value); err != nil {
		return fail(err, false)
	}
	s.stop(p)
	// Each verified generation is a recovery point. Only the final process
	// receives permission to serve requests.
	for index, g := range staged {
		value.Status.Step = index + 1
		if err := s.persist(value); err != nil {
			return fail(err, true)
		}
		if err := s.prepare(ctx, value.Active, g); err != nil {
			return fail(err, true)
		}
		next, err := s.start(ctx, g)
		if err != nil {
			return fail(err, true)
		}
		previous := value
		value.Previous, value.Active = value.Active, g
		value.Status.Version = g.Version
		last := index == len(staged)-1
		if last {
			value.Status.State = "complete"
			value.Status.Message = "更新完成"
		}
		if err := s.checkpoint(value); err != nil {
			s.stop(next)
			value = previous
			return fail(err, true)
		}
		if last {
			close(next.enable)
			return next, nil
		}
		s.stop(next)
	}
	return fail(errors.New("缺少升级步骤"), true)
}

func (s *supervisor) prepare(ctx context.Context, from, to generation) error {
	config, err := serverconfig.Open(s.Config)
	if err != nil {
		return err
	}
	// Retain the effective configuration and its locator alongside the source
	// checkpoint. The running deployment keeps its configured anchor.
	for _, entry := range []struct{ source, target string }{
		{config.Path(), "checkpoint-config.json"},
		{s.Config + ".location", "checkpoint-config.location"},
	} {
		destination := s.file(from, entry.target)
		if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := copyFile(entry.source, destination, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := s.snapshot(ctx, s.database(from), s.database(to)); err != nil {
		return err
	}
	return s.migrate(ctx, to, from.Schema)
}
