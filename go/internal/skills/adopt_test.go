package skills

import (
	"testing"

	"github.com/audichuang/aghub/go/internal/skill"
)

// Port of the unit tests of skills/adoption.rs, one subtest per Rust test.
func TestSameOwner(t *testing.T) {
	type row struct {
		existing  Owner
		requested skill.LockSource
		want      bool
	}
	for name, rows := range map[string][]row{
		"an_explicit_default_port_is_the_same_owner_but_another_port_is_not": {
			{Owner{Source: "o/r", SourceType: "github", SourceURL: "ssh://git@github.com:22/o/r.git"},
				skill.LockSource{Source: "o/r", SourceType: "github", SourceURL: "ssh://git@github.com/o/r.git"}, true},
			{Owner{Source: "o/r", SourceType: "git", SourceURL: "https://git.corp:443/o/r.git"},
				skill.LockSource{Source: "o/r", SourceType: "git", SourceURL: "https://git.corp/o/r.git"}, true},
			{Owner{Source: "o/r", SourceType: "github", SourceURL: "ssh://git@github.com:22/o/r.git"},
				skill.LockSource{Source: "o/r", SourceType: "github", SourceURL: "ssh://git@github.com:2222/o/r.git"}, false},
		},
		// npx records any self-hosted GitLab as "gitlab" without its host, so a
		// URL-less entry does not name gitlab.com.
		"a_url_less_gitlab_entry_refuses_a_full_gitlab_com_url": {
			{Owner{Source: "group/repo", SourceType: "gitlab", SourceURL: ""},
				skill.LockSource{Source: "group/repo", SourceType: "gitlab", SourceURL: "https://gitlab.com/group/repo.git"}, false},
			{Owner{Source: "o/r", SourceType: "gitlab", SourceURL: "https://gitlab.com/o/r.git"},
				skill.LockSource{Source: "o/r", SourceType: "gitlab"}, false},
		},
		"url_less_gitlab_entries_with_one_spelling_are_not_one_owner": {
			{Owner{Source: "o/r", SourceType: "gitlab", SourceURL: ""}, skill.LockSource{Source: "o/r", SourceType: "gitlab"}, false},
		},
		"a_dotted_gitlab_namespace_is_not_its_host_stripped_twin": {
			{Owner{Source: "gitlab.com/team/repo", SourceType: "gitlab", SourceURL: ""},
				skill.LockSource{Source: "team/repo", SourceType: "gitlab", SourceURL: "https://gitlab.com/team/repo.git"}, false},
			{Owner{Source: "gitlab.com/team/repo", SourceType: "gitlab", SourceURL: ""}, skill.LockSource{Source: "team/repo", SourceType: "gitlab"}, false},
		},
		"a_url_less_gitlab_entry_refuses_another_repo": {
			{Owner{Source: "o/r", SourceType: "gitlab", SourceURL: ""},
				skill.LockSource{Source: "o/other", SourceType: "gitlab", SourceURL: "https://gitlab.com/o/other.git"}, false},
		},
		"a_url_less_custom_remote_still_fails_closed": {
			{Owner{Source: "o/r", SourceType: "git", SourceURL: ""}, skill.LockSource{Source: "o/r", SourceType: "git"}, false},
			{Owner{Source: "o/r", SourceType: "git", SourceURL: ""},
				skill.LockSource{Source: "o/r", SourceType: "git", SourceURL: "https://git.example.com/o/r.git"}, false},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, r := range rows {
				if got := sameOwner(r.existing, r.requested); got != r.want {
					t.Errorf("sameOwner(%+v, %+v) = %t", r.existing, r.requested, got)
				}
			}
		})
	}
}
