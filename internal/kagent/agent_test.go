package kagent

import "testing"

func TestRelabelOnlyOwnedAndStripsServerFields(t *testing.T) {
	obj := Object{
		"metadata": map[string]any{"name": "cfo", "resourceVersion": "7", "managedFields": []any{1},
			"labels": map[string]any{PartOfLabel: PartOfValue, GroupLabel: "money"}},
		"spec":   map[string]any{},
		"status": map[string]any{"conditions": []any{}},
	}
	if err := relabel(obj, "ops"); err != nil {
		t.Fatal(err)
	}
	meta := obj["metadata"].(map[string]any)
	if meta["labels"].(map[string]any)[GroupLabel] != "ops" || meta["resourceVersion"] != "7" {
		t.Fatalf("metadata = %v", meta)
	}
	if _, ok := meta["managedFields"]; ok {
		t.Fatal("managedFields kept")
	}
	if _, ok := obj["status"]; ok {
		t.Fatal("status kept")
	}
	foreign := Object{"metadata": map[string]any{"labels": map[string]any{}}}
	if err := relabel(foreign, "ops"); err == nil {
		t.Fatal("foreign object must be refused")
	}
	if err := relabel(Object{"metadata": map[string]any{}}, "ops"); err == nil {
		t.Fatal("unlabelled object must be refused")
	}
}

func TestGroupName(t *testing.T) {
	for g, ok := range map[string]bool{"ops": true, "pi-dev": true, "Ops": false, "-x": false, "a b": false, "": false} {
		if groupName.MatchString(g) != ok {
			t.Errorf("%q: want %t", g, ok)
		}
	}
}

func TestSetLabelSetsRemovesAndRefusesForeign(t *testing.T) {
	obj := Object{
		"metadata": map[string]any{"name": "cfo", "resourceVersion": "3",
			"labels": map[string]any{PartOfLabel: PartOfValue}},
		"status": map[string]any{},
	}
	if err := setLabel(obj, AvatarLabel, "flower.orange"); err != nil {
		t.Fatal(err)
	}
	meta := obj["metadata"].(map[string]any)
	if meta["labels"].(map[string]any)[AvatarLabel] != "flower.orange" || meta["resourceVersion"] != "3" {
		t.Fatalf("metadata = %v", meta)
	}
	if _, ok := obj["status"]; ok {
		t.Fatal("status kept")
	}
	if err := setLabel(obj, AvatarLabel, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := meta["labels"].(map[string]any)[AvatarLabel]; ok {
		t.Fatal("label not removed")
	}
	foreign := Object{"metadata": map[string]any{"labels": map[string]any{}}}
	if setLabel(foreign, AvatarLabel, "round.teal") == nil {
		t.Fatal("foreign object must be refused")
	}
}
