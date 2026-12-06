package mcpserver_test

import "testing"

func TestMyGroupsCarryTheirMemberCount(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-other", "other@acme.test")
	session := h.connect(t, "sub-member", "member@acme.test")

	type group struct {
		Slug    string `json:"slug"`
		Members int64  `json:"member_count"`
	}
	var out struct {
		Groups   []group `json:"groups"`
		MyGroups []group `json:"my_groups"`
	}
	structured(t, session, "list_groups", map[string]any{}, &out)

	counts := map[string]int64{}
	for _, g := range out.Groups {
		counts[g.Slug] = g.Members
	}
	if len(out.MyGroups) == 0 {
		t.Fatal("not in any group; everyone is in Everyone")
	}
	for _, g := range out.MyGroups {
		if g.Members == 0 || g.Members != counts[g.Slug] {
			t.Errorf("my_groups says %s has %d members, groups says %d", g.Slug, g.Members, counts[g.Slug])
		}
	}
}
