package server

import (
	"database/sql"
	"embed"

	"github.com/GentleKingson/ocserv-pilot/internal/storage"
)

//go:embed migrations/*.sql
var migrations embed.FS

func OpenDB(path string) (*sql.DB, error) {
	return storage.Open(path, "server", migrations)
}
