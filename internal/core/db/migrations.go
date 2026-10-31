package db

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
)

//go:embed migrations
var embeddedMigrations embed.FS

const embeddedMigrationsDir = "migrations"

// migrationFileName is <6-digit version>_<owning module>_<description>.up.sql; migrations are forward-only.
var migrationFileName = regexp.MustCompile(`^([0-9]{6})_([a-z][a-z0-9]*)_([a-z0-9_]+)\.up\.sql$`)

type migrationSet struct {
	fsys   fs.FS
	dir    string
	latest uint
	files  []Migration
}

// Migration is one embedded migration file.
type Migration struct {
	Version uint
	File    string
}

// loadMigrationSet rejects files the migration source would otherwise skip silently, and gaps in the version sequence.
func loadMigrationSet(fsys fs.FS, dir string) (migrationSet, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return migrationSet{}, fmt.Errorf("db: read migrations: %w", err)
	}
	var latest uint
	var files []Migration
	for _, entry := range entries {
		m := migrationFileName.FindStringSubmatch(entry.Name())
		if entry.IsDir() || m == nil {
			return migrationSet{}, fmt.Errorf("db: migration %q is not named <6-digit version>_<module>_<description>.up.sql", entry.Name())
		}
		version, err := strconv.ParseUint(m[1], 10, 32)
		if err != nil {
			return migrationSet{}, fmt.Errorf("db: migration %q: %w", entry.Name(), err)
		}
		if uint(version) != latest+1 {
			return migrationSet{}, fmt.Errorf("db: migration %q: want version %06d next in the sequence", entry.Name(), latest+1)
		}
		latest = uint(version)
		files = append(files, Migration{Version: latest, File: entry.Name()})
	}
	if latest == 0 {
		return migrationSet{}, fmt.Errorf("db: no migrations in %s", dir)
	}
	return migrationSet{fsys: fsys, dir: dir, latest: latest, files: files}, nil
}

// LatestSchemaVersion is the schema version this binary's embedded migrations produce.
func LatestSchemaVersion() (uint, error) {
	set, err := loadMigrationSet(embeddedMigrations, embeddedMigrationsDir)
	if err != nil {
		return 0, err
	}
	return set.latest, nil
}
