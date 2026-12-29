// Package dbupgrade owns migration code shipped with a target service.
package dbupgrade

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	_ "modernc.org/sqlite"
)

const Schema = 8
const Window = 6

type step struct {
	from, to int
	sql      string
}

// Each entry converts the preceding published schema to its successor.
//
//go:embed schema7.sql
var schema7 string

//go:embed schema8.sql
var schema8 string

var migrations = []step{{6, 7, schema7}, {7, 8, schema8}}

func Open(path, mode string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name := filepath.ToSlash(absolute)
	if runtime.GOOS == "windows" && filepath.VolumeName(absolute) != "" && name[0] != '/' {
		name = "/" + name
	}
	dsn := url.URL{Scheme: "file", Path: name}
	dsn.RawQuery = "mode=" + mode + "&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn.String())
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

func Snapshot(ctx context.Context, source, destination string) error {
	db, err := Open(source, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", destination); err != nil {
		return err
	}
	if err := os.Chmod(destination, 0600); err != nil {
		return err
	}
	file, err := os.OpenFile(destination, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func Migrate(ctx context.Context, path string, from int) error {
	return migrate(ctx, path, from, Schema, migrations)
}

func migrate(ctx context.Context, path string, from, target int, steps []step) error {
	if len(steps) > Window {
		return errors.New("数据库迁移超出当前版本窗口")
	}
	db, err := Open(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	var current int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current != from || current > target {
		return fmt.Errorf("数据库来源结构为 %d，声明来源 %d，目标 %d", current, from, target)
	}
	for current != target {
		var next step
		for _, candidate := range steps {
			if candidate.from == current {
				next = candidate
				break
			}
		}
		if next.to <= current || next.to > target {
			return fmt.Errorf("缺少从结构 %d 到 %d 的迁移路线", current, target)
		}
		if err := apply(ctx, db, next); err != nil {
			return fmt.Errorf("数据库迁移 %d → %d: %w", current, next.to, err)
		}
		current = next.to
	}
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return errors.Join(errors.New("SQLite 完整性检查无结果"), rows.Err())
	}
	var result string
	if err := rows.Scan(&result); err != nil {
		return err
	}
	if result != "ok" || rows.Next() {
		return errors.New("SQLite 完整性检查未通过")
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	return foreignKeys(ctx, db)
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func foreignKeys(ctx context.Context, db queryer) error {
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("SQLite 外键检查未通过")
	}
	return rows.Err()
}

func apply(ctx context.Context, db *sql.DB, s step) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.sql); err != nil {
		return err
	}
	if err := foreignKeys(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", s.to)); err != nil {
		return err
	}
	return tx.Commit()
}

// DirectFloor verifies the current bundle contains one contiguous window.
func DirectFloor() (int, error) {
	if len(migrations) > Window {
		return 0, errors.New("数据库迁移超出当前版本窗口")
	}
	floor := Schema
	for i := len(migrations) - 1; i >= 0; i-- {
		s := migrations[i]
		if s.to != floor || s.from < 1 || s.from >= s.to || s.sql == "" {
			return 0, errors.New("数据库迁移窗口必须连续且按结构版本排序")
		}
		floor = s.from
	}
	return floor, nil
}
