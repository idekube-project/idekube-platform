// Command tenantsqlcheck checks the table names in the SQL string constants of non-test Go files:
//
//   - tenant-scope: SQL that reads or changes a tenant table needs a {scope:<column>} marker. Tenant tables are those
//     that the migrations give a team_id column. A marker can only be executed through db.Repository, which requires a
//     TenantScope and expands it; PostgreSQL rejects it anywhere else. INSERT ... VALUES (with or without ON CONFLICT)
//     needs no marker: the row carries its team_id and authorizing the target team is the caller's job. The SELECT
//     part of INSERT ... SELECT still does.
//   - db-own-tables: SQL in the db package (-db-dir) names only tables that db migrations create, system catalogs, and
//     its own CTEs.
//   - db-private-tables: SQL outside the db package never names the tables listed in -db-private-tables, which must be
//     db-owned.
//
// Usage: tenantsqlcheck -migrations <dir> -db-dir <dir> [-db-private-tables <t1,t2>] <root> [<root>]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	exitViolations = 1
	exitUsage      = 2
)

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tenantsqlcheck:", err)
	}
	os.Exit(code)
}

func run(args []string, stdout io.Writer) (int, error) {
	flags := flag.NewFlagSet("tenantsqlcheck", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	migrations := flags.String("migrations", "", "directory of <version>_<module>_<description>.up.sql migrations")
	dbDir := flags.String("db-dir", "", "directory of the db package, whose SQL may name only db-owned tables")
	private := flags.String("db-private-tables", "", "comma-separated db-owned tables that SQL outside -db-dir must not name")
	if err := flags.Parse(args); err != nil {
		return exitUsage, err
	}
	if *migrations == "" || *dbDir == "" || flags.NArg() == 0 {
		return exitUsage, errors.New("usage: tenantsqlcheck -migrations <dir> -db-dir <dir> [-db-private-tables <t1,t2>] <root> [<root>]")
	}
	var privateTables []string
	if *private != "" {
		privateTables = strings.Split(*private, ",")
	}
	count, err := check(*migrations, *dbDir, privateTables, flags.Args(), stdout)
	if err != nil {
		return exitViolations, err
	}
	if count > 0 {
		return exitViolations, fmt.Errorf("%d violation(s)", count)
	}
	return 0, nil
}

func check(migrationsDir, dbDir string, privateTables []string, roots []string, out io.Writer) (int, error) {
	tables, err := loadSchema(migrationsDir)
	if err != nil {
		return 0, err
	}
	r := rules{tenant: tables.tenantTables(), dbOwned: tables.ownedBy(dbModule), private: map[string]bool{}, dbDir: dbDir}
	for _, name := range privateTables {
		if !r.dbOwned[name] {
			return 0, fmt.Errorf("-db-private-tables: %q is not created by a db migration", name)
		}
		r.private[name] = true
	}
	count := 0
	for _, root := range roots {
		violations, err := checkTree(root, r)
		if err != nil {
			return count, err
		}
		for _, v := range violations {
			if rel, err := filepath.Rel(root, v.pos.Filename); err == nil {
				v.pos.Filename = rel
			}
			if _, err := fmt.Fprintln(out, v); err != nil {
				return count, fmt.Errorf("write report: %w", err)
			}
			count++
		}
	}
	return count, nil
}
