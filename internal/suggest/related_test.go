package suggest

import "testing"

func TestAddRelated(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{
			name: "no section yet",
			body: "# Deploy\n\nSteps.\n",
			want: "# Deploy\n\nSteps.\n\n## Related\n\n- [Rollback](rollback.md)\n",
		},
		{
			name: "joins the existing list rather than starting a second",
			body: "# Deploy\n\n## Related\n\n- [Health checks](health.md)\n",
			want: "# Deploy\n\n## Related\n\n- [Health checks](health.md)\n- [Rollback](rollback.md)\n",
		},
		{
			name: "stays inside its section when another follows",
			body: "# Deploy\n\n## Related\n\n- [Health checks](health.md)\n\n## Notes\n\nKeep this.\n",
			want: "# Deploy\n\n## Related\n\n- [Health checks](health.md)\n- [Rollback](rollback.md)\n\n## Notes\n\nKeep this.\n",
		},
		{
			name: "an empty section",
			body: "# Deploy\n\n## Related\n",
			want: "# Deploy\n\n## Related\n\n- [Rollback](rollback.md)\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := addRelated(tc.body, "Rollback", "rollback.md"); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

// A title is prose and may contain brackets; unescaped, they end the link
// text early and the link renders as garbage.
func TestLinkTextIsEscaped(t *testing.T) {
	got := addRelated("# X\n", "Runbook [draft]", "r.md")
	want := "# X\n\n## Related\n\n- [Runbook \\[draft\\]](r.md)\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
