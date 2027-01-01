package prompt

import "testing"

func TestParseGitStatus(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"clean", "", ""},
		{"staged", "A  a\nM  b\nR  c -> d\n", "+3"},
		{"modified", " M a\n D b\n", "~2"},
		{"untracked", "?? a\n?? b/\n", "?2"},
		{"both sides", "MM a\n", "+1 ~1"},
		{"all", "A  a\n M b\n?? c\n?? d\n", "+1 ~1 ?2"},
		{"unmerged", "UU a\nAA b\nDD c\nAU d\n", "~4"},
		{"ignored", "!! a\n", ""},
	}
	for _, tt := range tests {
		if got := ParseGitStatus(tt.in); got != tt.want {
			t.Errorf("%s: ParseGitStatus(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}
