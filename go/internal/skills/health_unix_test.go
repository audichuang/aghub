//go:build !windows

package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

func TestSymlinkedMasterIsReportedAsUnsafe(t *testing.T) {
	root := tempDir(t)
	link(t, writeSkill(t, filepath.Join(root, "outside", "loose"), "loose"), filepath.Join(root, "store", "loose"))
	rows := buildRows("global", filepath.Join(root, "store"), nil)
	if len(rows) != 1 || rows[0].Master != MasterLink || rows[0].Health != "master-is-symlink" {
		t.Errorf("%+v", rows)
	}
}

func TestInspectDistinguishesEveryOccupant(t *testing.T) {
	root := tempDir(t)
	at := func(rel string) string { return filepath.Join(root, rel) }
	master := writeSkill(t, at("master/foo"), "foo")
	link(t, master, at("linked/foo"))
	link(t, at("gone"), at("dangling/foo"))
	link(t, writeSkill(t, at("other/foo"), "foo"), at("foreign/foo"))
	writeSkill(t, at("conflict/foo"), "foo")
	for dir, want := range map[string]LinkState{
		"missing": Missing, "linked": Linked, "dangling": Dangling, "foreign": ForeignLink, "conflict": RealPathConflict,
	} {
		if got := inspect(master, at(dir), "foo"); got != want {
			t.Errorf("%s: %s, want %s", dir, got, want)
		}
	}
	// The slot is named after the sanitized skill name.
	pdf := writeSkill(t, at("master/pdf-tools"), "PDF Tools")
	link(t, pdf, at("linked/pdf-tools"))
	if got := inspect(pdf, at("linked"), "PDF Tools"); got != Linked {
		t.Errorf("unsanitized name: %s", got)
	}
}

// Where repair would act or refuse, doctor must not say clean.
func TestAuditAgreesWithRepair(t *testing.T) {
	setup := func(t *testing.T) (root, store string) {
		root = tempDir(t)
		store = filepath.Join(root, ".aghub")
		writeSkill(t, filepath.Join(store, "foo"), "foo")
		return root, store
	}
	audit := func(root, store string, agent model.AgentType) LinkAudit {
		return auditLinks("foo", store, root, model.ProjectOnly, []model.AgentType{agent}, true)
	}
	t.Run("a_two_hop_chain_is_an_issue_not_a_healthy_link", func(t *testing.T) {
		root, store := setup(t)
		shared := filepath.Join(root, ".agents/skills/foo")
		link(t, filepath.Join(store, "foo"), shared)
		link(t, shared, filepath.Join(root, ".claude/skills/foo"))
		if a := audit(root, store, "claude"); a.State != issues || a.Agents[0].State != Chain {
			t.Errorf("%+v", a)
		}
	})
	t.Run("an_aliased_master_stays_an_issue_because_repair_refuses_it", func(t *testing.T) {
		root, store := setup(t)
		link(t, store, filepath.Join(root, ".cline/skills"))
		if a := audit(root, store, "cline"); a.State != issues || a.Agents[0].State != RealPathConflict {
			t.Errorf("%+v", a)
		}
	})
	t.Run("a_linked_master_is_a_per_agent_fault_only_where_a_slot_exists", func(t *testing.T) {
		root := tempDir(t)
		master := filepath.Join(root, ".aghub/foo")
		link(t, writeSkill(t, filepath.Join(root, "elsewhere/foo"), "foo"), master)
		claude := filepath.Join(root, ".claude/skills")
		if got := inspect(master, claude, "foo"); got != Missing {
			t.Errorf("no slot: %s", got)
		}
		link(t, master, filepath.Join(claude, "foo"))
		if got := inspect(master, claude, "foo"); got != MasterUnusable {
			t.Errorf("with a slot: %s", got)
		}
	})
}

func TestReportProjectCases(t *testing.T) {
	const lockFile = `{"version":1,"skills":{"PDF Tools":` + projectLockEntry + `}}`
	setup := func(t *testing.T) (root, master string) {
		root = tempDir(t)
		write(t, filepath.Join(root, "skills-lock.json"), lockFile)
		return root, writeSkill(t, filepath.Join(root, ".aghub/pdf-tools"), "PDF Tools")
	}
	t.Run("report_unsanitized_name_is_healthy_and_linked", func(t *testing.T) {
		root, master := setup(t)
		link(t, master, filepath.Join(root, ".claude/skills/pdf-tools"))
		rows := reportProject(t, root, "claude")
		if len(rows) != 1 || rows[0].Skill != "PDF Tools" || rows[0].Health != "ok" || rows[0].Master != MasterDir ||
			rows[0].LinkAudit.State != verified || rows[0].LinkAudit.Agents[0].State != Linked {
			t.Errorf("%+v", rows)
		}
	})
	t.Run("report_dangling_referrer_is_an_issue", func(t *testing.T) {
		root, _ := setup(t)
		link(t, filepath.Join(root, "gone"), filepath.Join(root, ".claude/skills/pdf-tools"))
		rows := reportProject(t, root, "claude")
		if len(rows) != 1 || rows[0].LinkAudit.State != issues || rows[0].LinkAudit.Agents[0].State != Dangling ||
			rows[0].IssueAxis() != "links" {
			t.Errorf("%+v", rows)
		}
	})
	t.Run("report_unreadable_skill_md_is_invalid_not_orphan", func(t *testing.T) {
		root, master := setup(t)
		denyAccess(t, filepath.Join(master, "SKILL.md"))
		if rows := reportProject(t, root); len(rows) != 1 || rows[0].Health != "invalid-skill" || rows[0].Master != MasterDir {
			t.Errorf("%+v", rows)
		}
	})
	t.Run("report_shared_slot_referrer_is_linked", func(t *testing.T) {
		root, master := setup(t)
		// Grok's own slot is empty; it also reads the shared one.
		shared := filepath.Join(root, ".agents/skills/pdf-tools")
		link(t, master, shared)
		if err := os.MkdirAll(filepath.Join(root, ".grok/skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		rows := reportProject(t, root, "grok")
		if a := rows[0].LinkAudit; a.State != verified || a.Agents[0].State != Linked || *a.Agents[0].Path != shared {
			t.Errorf("%+v", a)
		}
	})
}

func TestReportGlobalScopeDoesNotReadTheProjectLock(t *testing.T) {
	w := newRepairWorld(t) // a temp home
	w.lockNames("proj-only")
	t.Chdir(w.root)
	write(t, filepath.Join(os.Getenv("XDG_STATE_HOME"), "skills", ".skill-lock.json"),
		`{"version":3,"skills":{"glob-only":{"source":"owner/glob","sourceType":"github","sourceUrl":"https://github.com/owner/glob","skillPath":"SKILL.md","skillFolderHash":"","installedAt":"t","updatedAt":"t"}}}`)
	rows, err := Report(model.WriteScope{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Skill != "glob-only" || rows[0].Health != "orphan-lock" {
		t.Errorf("%+v", rows)
	}
}
