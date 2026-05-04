package provider

import (
	"testing"
)

func makeGroup(id string, min, max int, servers []Server) *NodeGroup {
	ng := &NodeGroup{
		cfg: &NodeGroupConfig{
			ID:      id,
			MinSize: min,
			MaxSize: max,
		},
	}
	ng.servers = servers
	return ng
}

func TestNodeGroup_ID(t *testing.T) {
	ng := makeGroup("workers", 1, 5, nil)
	if ng.ID() != "workers" {
		t.Fatalf("want %q, got %q", "workers", ng.ID())
	}
}

func TestNodeGroup_MinMaxSize(t *testing.T) {
	ng := makeGroup("workers", 2, 8, nil)
	if ng.MinSize() != 2 {
		t.Fatalf("MinSize: want 2, got %d", ng.MinSize())
	}
	if ng.MaxSize() != 8 {
		t.Fatalf("MaxSize: want 8, got %d", ng.MaxSize())
	}
}

func TestNodeGroup_TargetSize(t *testing.T) {
	srvs := []Server{{ID: "aaa"}, {ID: "bbb"}}
	ng := makeGroup("workers", 0, 10, srvs)
	if ng.TargetSize() != 2 {
		t.Fatalf("want 2, got %d", ng.TargetSize())
	}
}

func TestNodeGroup_Nodes(t *testing.T) {
	srvs := []Server{
		{ID: "aaa-111"},
		{ID: "bbb-222"},
	}
	ng := makeGroup("workers", 0, 10, srvs)
	ids := ng.Nodes()
	if len(ids) != 2 {
		t.Fatalf("want 2 nodes, got %d", len(ids))
	}
	if ids[0] != "openstack:///aaa-111" {
		t.Errorf("want %q, got %q", "openstack:///aaa-111", ids[0])
	}
	if ids[1] != "openstack:///bbb-222" {
		t.Errorf("want %q, got %q", "openstack:///bbb-222", ids[1])
	}
}

func TestNodeGroup_BelongsToGroup(t *testing.T) {
	srvs := []Server{{ID: "aaa-111"}}
	ng := makeGroup("workers", 0, 10, srvs)

	if !ng.BelongsToGroup("openstack:///aaa-111") {
		t.Error("should belong to group")
	}
	if ng.BelongsToGroup("openstack:///zzz-999") {
		t.Error("should not belong to group")
	}
	if ng.BelongsToGroup("") {
		t.Error("empty providerID should not belong to group")
	}
}

func TestNodeGroup_BelongsToGroup_BadProviderID(t *testing.T) {
	srvs := []Server{{ID: "aaa"}}
	ng := makeGroup("workers", 0, 10, srvs)

	// Malformed providerID must not match.
	if ng.BelongsToGroup("not-a-provider-id") {
		t.Error("malformed providerID should not match")
	}
}

func TestNodeGroup_IncreaseSize_NegativeDelta(t *testing.T) {
	ng := makeGroup("workers", 0, 10, nil)
	err := ng.IncreaseSize(nil, -1, nil)
	if err == nil {
		t.Fatal("expected error for negative delta")
	}
}

func TestNodeGroup_IncreaseSize_ZeroDelta(t *testing.T) {
	ng := makeGroup("workers", 0, 10, nil)
	err := ng.IncreaseSize(nil, 0, nil)
	if err == nil {
		t.Fatal("expected error for zero delta")
	}
}

func TestNodeGroup_IncreaseSize_ExceedsMax(t *testing.T) {
	srvs := []Server{{ID: "a"}, {ID: "b"}}
	ng := makeGroup("workers", 0, 3, srvs)
	// current=2, max=3, delta=2 → would reach 4, exceeds max
	err := ng.IncreaseSize(nil, 2, nil)
	if err == nil {
		t.Fatal("expected error when delta exceeds maxSize")
	}
}

func TestProviderID(t *testing.T) {
	got := providerID("abc-123")
	want := "openstack:///abc-123"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestServerIDFromProviderID(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"openstack:///abc-123", "abc-123"},
		{"openstack:///", ""},
		{"openstack://abc", ""},
		{"", ""},
		{"not-a-provider-id", ""},
	}
	for _, tc := range cases {
		got := serverIDFromProviderID(tc.input)
		if got != tc.want {
			t.Errorf("serverIDFromProviderID(%q): want %q, got %q", tc.input, tc.want, got)
		}
	}
}
