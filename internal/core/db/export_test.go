package db

import "io/fs"

// NewMigratorFromFS lets external tests run the migration framework on fixture migration sets.
func NewMigratorFromFS(dsn string, session SessionConfig, migration MigrationConfig, fsys fs.FS, dir string) (*Migrator, error) {
	set, err := loadMigrationSet(fsys, dir)
	if err != nil {
		return nil, err
	}
	return newMigrator(dsn, session, migration, set)
}

// MigrationLockClass and MigrationLockObject are the two keys of the advisory lock Migrator.Up holds.
const (
	MigrationLockClass  = advisoryLockClass
	MigrationLockObject = migrationLockObject
)
