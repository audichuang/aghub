package git

import (
	"slices"
	"strings"
	"testing"
)

const (
	oidA = "1234567890abcdef1234567890abcdef12345678"
	oidT = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	oidB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestSelectRefOID(t *testing.T) {
	head := Ref{Name: "HEAD", Object: oidA, Target: "refs/heads/main"}
	for _, c := range []struct {
		refs   []Ref
		wanted *string
		want   string
	}{
		{[]Ref{{Name: "refs/heads/main", Object: oidA}}, new("main"), oidA},
		// The peeled commit, not the tag object.
		{[]Ref{{Name: "refs/tags/v1.0", Tag: oidT, Object: oidB}}, new("v1.0"), oidB},
		{[]Ref{head, {Name: "refs/heads/main", Object: oidA}}, nil, oidA},
		{[]Ref{{Name: "HEAD", Object: oidA}}, nil, oidA},
		// An empty name is not the default branch.
		{[]Ref{head}, new(""), ""},
		{[]Ref{{Name: "refs/heads/main", Object: oidA}}, new("nope"), ""},
	} {
		if got, ok := SelectRefOID(c.refs, c.wanted); got != c.want || ok != (c.want != "") {
			t.Errorf("%v = %q, want %q", c.refs, got, c.want)
		}
	}
}

func TestDefaultBranchFromRefs(t *testing.T) {
	refs := []Ref{
		{Name: "HEAD", Object: oidA, Target: "refs/heads/develop"},
		{Name: "refs/heads/develop", Object: oidA},
		{Name: "refs/heads/main", Object: oidA},
	}
	if got := DefaultBranchFromRefs(refs); got != "develop" {
		t.Error(got)
	}
	refs[0].Target = ""
	if got := DefaultBranchFromRefs(refs); got != "" {
		t.Error(got)
	}
}

func TestBranchesFromRemoteRefs(t *testing.T) {
	got := branchesFromRemoteRefs([]Ref{
		{Name: "refs/heads/main", Object: oidA},
		{Name: "HEAD", Object: oidA, Target: "refs/heads/main"},
		{Name: "HEAD", Target: "refs/heads/develop"},
		{Name: "refs/heads/release", Tag: oidT, Object: oidB},
	})
	if !slices.Equal(got, []string{"develop", "main", "release"}) {
		t.Error(got)
	}
}

func TestParseRefAdvertisement(t *testing.T) {
	got := parseRefAdvertisement(strings.Join([]string{
		"ref: refs/heads/main\tHEAD",
		oidA + "\tHEAD",
		oidA + "\trefs/heads/main",
		oidT + "\trefs/tags/v1",
		oidB + "\trefs/tags/v1^{}",
		"",
	}, "\r\n"))
	want := []Ref{
		{Name: "HEAD", Object: oidA, Target: "refs/heads/main"},
		{Name: "refs/heads/main", Object: oidA},
		{Name: "refs/tags/v1", Tag: oidT, Object: oidB},
	}
	if !slices.Equal(got, want) {
		t.Error(got)
	}
}

func TestParseLsRemoteHeads(t *testing.T) {
	got := parseLsRemoteHeads("deadbeef\trefs/heads/main\ncafebabe\trefs/heads/develop\n0badf00d\trefs/heads/feature/x\n")
	if !slices.Equal(got, []string{"develop", "feature/x", "main"}) {
		t.Error(got)
	}
	got = parseLsRemoteHeads("deadbeef\trefs/tags/v1.0\ncafebabe\trefs/heads/main\n")
	if !slices.Equal(got, []string{"main"}) {
		t.Error(got)
	}
}

func TestClassifyRef(t *testing.T) {
	for in, pinned := range map[string]bool{
		"0123456789abcdef0123456789abcdef01234567": true,
		"0123456789ABCDEF0123456789ABCDEF01234567": true,
		"main": false,
		"0123456789abcdef0123456789abcdef0123456":  false,
		"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz": false,
		"": false,
	} {
		if got := ClassifyRef(&in); got != (RefKind{pinned, &in}) {
			t.Errorf("%q = %v", in, got)
		}
	}
	if got := ClassifyRef(nil); got != (RefKind{}) {
		t.Error(got)
	}
}

// One U+FFFD per invalid sequence, as from_utf8_lossy; a truncated character is
// one sequence.
func TestLossy(t *testing.T) {
	for in, want := range map[string]string{
		"ok é": "ok é", "\xff\xfe.txt": "��.txt", "\xe2\x82x": "�x", "\xf0\x9f\x98": "�",
		"\xe0\x80\xaf": "���", "\xed\xa0\x80": "���", "\xf0\x80": "��",
	} {
		if got := lossy(in); got != want {
			t.Errorf("%q = %q", in, got)
		}
	}
	if got := branchesFromRemoteRefs(parseRefAdvertisement("aaaa\trefs/heads/\xff\xfe\n")); !slices.Equal(got, []string{"��"}) {
		t.Errorf("%q", got)
	}
	if got := parseLsRemoteHeads("aaaa\trefs/heads/\xff\xfe\n"); !slices.Equal(got, []string{"��"}) {
		t.Errorf("%q", got)
	}
}

func TestCurrentBranchAtPath(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "trunk")
	if b, ok := CurrentBranchAtPath(dir); !ok || b != "trunk" {
		t.Error(b, ok)
	}
	// No discovery upward: a sub-directory is not a repository.
	writeT(t, dir+"/sub/a", "")
	if _, ok := CurrentBranchAtPath(dir + "/sub"); ok {
		t.Error("sub-directory resolved")
	}
	if _, ok := CurrentBranchAtPath(t.TempDir()); ok {
		t.Error("non-repo resolved")
	}
}
