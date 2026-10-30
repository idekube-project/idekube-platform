// Command tenantsqlcheck fails when Go code holds SQL on a tenant table without a {scope:<column>} marker.
//
// Tenant tables are those that the migrations give a team_id column. A marker can only be executed through
// db.Repository, which requires a TenantScope and expands the marker; PostgreSQL rejects it anywhere else. So SQL on a
// tenant table either carries a marker and is scoped, or is reported here.
//
// Usage: tenantsqlcheck -migrations <dir> <root> [<root>]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	migrations := flags.String("migrations", "", "directory of *.up.sql migrations that define the tenant tables")
	if err := flags.Parse(args); err != nil {
		return exitUsage, err
	}
	if *migrations == "" || flags.NArg() == 0 {
		return exitUsage, errors.New("usage: tenantsqlcheck -migrations <dir> <root> [<root>]")
	}
	count, err := check(*migrations, flags.Args(), stdout)
	if err != nil {
		return exitViolations, err
	}
	if count > 0 {
		return exitViolations, fmt.Errorf("%d violation(s)", count)
	}
	return 0, nil
}

func check(migrationsDir string, roots []string, out io.Writer) (int, error) {
	tenant, err := tenantTables(migrationsDir)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, root := range roots {
		violations, err := checkTree(root, tenant)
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
