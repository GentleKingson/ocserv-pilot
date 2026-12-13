package storage

import (
	"database/sql"
	"embed"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite"
)

func Open(path, role string, migrations embed.FS) (*sql.DB, error) {
	db, err := connect(path, "rwc")
	if err != nil {
		return nil, err
	}
	if err := migrate(db, role, migrations); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// OpenExisting 供服务账户诊断，禁止创建数据库或执行迁移。
func OpenExisting(path string) (*sql.DB, error) { return connect(path, "rw") }

// OpenReader 复用相同的连接设置，只读打开已迁移的 WAL 库。
func OpenReader(path string) (*sql.DB, error) { return connect(path, "ro") }

func connect(path, mode string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	u.RawQuery = "mode=" + mode + "&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func migrate(db *sql.DB, role string, migrations embed.FS) error {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
        id INTEGER PRIMARY KEY CHECK(id=1), role TEXT NOT NULL, version INTEGER NOT NULL CHECK(version>=0)
    )`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO schema_version VALUES(1, ?, 0) ON CONFLICT(id) DO NOTHING`, role); err != nil {
		return err
	}
	var version int
	var actual string
	if err := tx.QueryRow(`SELECT role, version FROM schema_version WHERE id=1`).Scan(&actual, &version); err != nil {
		return err
	}
	if actual != role || version > len(files) {
		return fmt.Errorf("数据库角色或版本与 %s 不兼容", role)
	}
	for i, file := range files {
		if file.Name() != fmt.Sprintf("%03d.sql", i+1) {
			return fmt.Errorf("迁移编号不连续: %s", file.Name())
		}
		if i < version {
			continue
		}
		script, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(script)); err != nil {
			return fmt.Errorf("%s %s: %w", role, file.Name(), err)
		}
		if _, err := tx.Exec(`UPDATE schema_version SET version=?`, i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}
