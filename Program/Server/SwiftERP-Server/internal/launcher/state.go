package launcher

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"swifterp/internal/dbupgrade"
	"swifterp/internal/release"
)

type generation struct {
	release.Identity
	Directory string `json:"directory"`
}

type Status struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Target  string `json:"target,omitempty"`
	Message string `json:"message,omitempty"`
	Step    int    `json:"step,omitempty"`
	Total   int    `json:"total,omitempty"`
}

type state struct {
	Active   generation `json:"active"`
	Previous generation `json:"previous"`
	Backup   generation `json:"backup"`
	Status   Status     `json:"status"`
}

func loadState(ctx context.Context, db *sql.DB) (state, error) {
	var saved state
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS state (id INTEGER PRIMARY KEY CHECK (id=1), value BLOB NOT NULL)"); err != nil {
		return saved, err
	}
	var data []byte
	err := db.QueryRowContext(ctx, "SELECT value FROM state WHERE id=1").Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return saved, err
	}
	for _, item := range []generation{saved.Active, saved.Previous, saved.Backup} {
		// SQLite is private to the launcher, but confine all generation paths.
		if item.Directory != "" && (!strings.HasPrefix(item.Directory, "generation-") || filepath.Base(item.Directory) != item.Directory) {
			return saved, errors.New("更新状态中的运行目录无效")
		}
	}
	return saved, nil
}

func saveState(db *sql.DB, value state) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO state(id,value) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value", data)
	return err
}

func (s *supervisor) newGeneration(identity release.Identity) (generation, error) {
	directory, err := os.MkdirTemp(s.root, "generation-")
	if err != nil {
		return generation{}, err
	}
	return generation{Identity: identity, Directory: filepath.Base(directory)}, nil
}

func (s *supervisor) file(g generation, name string) string {
	return filepath.Join(s.root, g.Directory, name)
}

func (s *supervisor) executable(g generation) string {
	return s.file(g, release.Executable("swifterp", s.platform))
}

func (s *supervisor) database(g generation) string {
	return s.file(g, "swifterp.sqlite3")
}

func (s *supervisor) snapshot(ctx context.Context, source, destination string) error {
	if err := dbupgrade.Snapshot(ctx, source, destination); err != nil {
		return err
	}
	for _, suffix := range []string{".account-key", ".setup-key"} {
		if err := copyFile(source+suffix, destination+suffix, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func copyFile(source, destination string, executable bool) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("源文件须为普通文件: %s", source)
	}
	mode := os.FileMode(0600)
	if executable {
		mode = 0700
	}
	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Sync(), output.Close())
}

func (s *supervisor) prune(value state) {
	keep := make(map[string]bool)
	for _, g := range []generation{value.Active, value.Previous, value.Backup} {
		keep[g.Directory] = true
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "generation-") && !keep[entry.Name()] {
			os.RemoveAll(filepath.Join(s.root, entry.Name()))
		}
	}
}
