package storage

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
)

func TestStorageMaintainPermissionsAndOverrides(t *testing.T) {
	t.Parallel()
	m := (&Volumes{}).Module()

	var names []string
	for _, p := range m.Permissions {
		names = append(names, p.Name)
	}
	for _, want := range []string{Read, Maintain, Manage} {
		if !slices.Contains(names, want) {
			t.Fatalf("missing permission %q in %v", want, names)
		}
	}

	op := m.Grants["operator"]
	if !slices.Contains(op, Read) || !slices.Contains(op, Maintain) {
		t.Fatalf("operator grants = %v, want %q and %q", op, Read, Maintain)
	}
	if slices.Contains(op, Manage) {
		t.Fatalf("operator grants must not include %q: %v", Manage, op)
	}

	adm := m.Grants["admin"]
	for _, want := range []string{Read, Maintain, Manage} {
		if !slices.Contains(adm, want) {
			t.Fatalf("admin grants = %v, missing %q", adm, want)
		}
	}

	principal := func(perms ...string) *authz.Principal {
		return authz.NewPrincipal(uuid.New(), "u", []string{"custom"}, map[string][]string{"custom": perms})
	}

	maintainOnly := principal(Maintain)
	if ov := readOverride(maintainOnly); ov.Read != Maintain || ov.Manage != Manage {
		t.Errorf("readOverride(maintain) = %+v, want Read=%q Manage=%q", ov, Maintain, Manage)
	}
	if ov := maintainOverride(maintainOnly); ov.Read != Read || ov.Manage != Maintain {
		t.Errorf("maintainOverride(maintain) = %+v, want Read=%q Manage=%q", ov, Read, Maintain)
	}

	manageOnly := principal(Manage)
	if ov := readOverride(manageOnly); ov.Read != Read || ov.Manage != Manage {
		t.Errorf("readOverride(manage) = %+v, want Read=%q Manage=%q", ov, Read, Manage)
	}
	if ov := maintainOverride(manageOnly); ov.Read != Read || ov.Manage != Manage {
		t.Errorf("maintainOverride(manage) = %+v, want Read=%q Manage=%q", ov, Read, Manage)
	}
}
