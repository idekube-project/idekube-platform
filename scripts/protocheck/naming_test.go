package main

import (
	"slices"
	"testing"
)

// Every acronym-casing, scope-position, and scope-split violation of the fixture is reported, and none of its correct
// names (ListIDERules, ListIDEs, GetMySSHKeys, GetTeam, CreateChildTeam, SendTeam, DescribePlatform, PatchIdentity,
// PathPattern, ...) is.
func TestNamingRules(t *testing.T) {
	const casing = "; initialisms keep one casing in generated names, write "
	const scoped = "; scope-split RPCs are named <Verb><My|Team|Platform><Noun>"
	got, _ := checkLines(fixtureFiles(t, "naming", "other"))
	assertLines(t, "findings", got, []string{
		`idekube/naming/v1/naming.proto: [acronym-casing] RPC name GetIdeUrl spells IDE as "Ide"` + casing + `"IDE"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] RPC name GetIdeUrl spells URL as "Url"` + casing + `"URL"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] RPC name ListIdeRules spells IDE as "Ide"` + casing + `"IDE"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] RPC name ListPats spells PAT as "Pats"` + casing + `"PATs"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] RPC name RotateSshKey spells SSH as "Ssh"` + casing + `"SSH"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] enum name IdeKind spells IDE as "Ide"` + casing + `"IDE"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] enum name SshMode spells SSH as "Ssh"` + casing + `"SSH"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] message name PatToken spells PAT as "Pat"` + casing + `"PAT"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] message name UrlRef spells URL as "Url"` + casing + `"URL"`,
		`idekube/naming/v1/naming.proto: [acronym-casing] service name SshTunnelService spells SSH as "Ssh"` + casing + `"SSH"`,
		`idekube/naming/v1/naming.proto: [scope-position] RPC GetMy uses the scope word My as word 2 of 2` + scoped,
		`idekube/naming/v1/naming.proto: [scope-position] RPC GetTeamMySettings uses the scope word My as word 3 of 4` + scoped,
		`idekube/naming/v1/naming.proto: [scope-position] RPC PlatformReset uses the scope word Platform as word 1 of 2` + scoped,
		`idekube/naming/v1/naming.proto: [scope-split] RPC GetEffectiveRole is split by scope (GetTeamEffectiveRole, GetMyEffectiveRole in package idekube.naming.v1); name it Get<My|Team|Platform>EffectiveRole`,
		`idekube/naming/v1/naming.proto: [scope-split] RPC ListTeams is split by scope (ListMyTeams, ListPlatformTeams in package idekube.naming.v1); name it List<My|Team|Platform>Teams`,
	})
}

func TestSplitWords(t *testing.T) {
	tests := map[string][]string{
		"ListIDERules":           {"List", "IDE", "Rules"},
		"GetMySSHKeys":           {"Get", "My", "SSH", "Keys"},
		"CreatePlatformRootTeam": {"Create", "Platform", "Root", "Team"},
		"ResetShardWorkloadCA":   {"Reset", "Shard", "Workload", "CA"},
		"Get":                    {"Get"},
		"V2Thing":                {"V2", "Thing"},
	}
	for name, want := range tests {
		if got := splitWords(name); !slices.Equal(got, want) {
			t.Errorf("splitWords(%q) = %q, want %q", name, got, want)
		}
	}
}
