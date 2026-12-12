package core

import "testing"

func TestCloneMapIsolatesNestedCollections(t *testing.T) {
	labels := map[string]string{"id": "original"}
	rows := []map[string]any{{"labels": labels}}
	input := Map{"rows": rows, "items": []Map{{"labels": labels}}}
	copy := CloneMap(input)
	labels["id"] = "changed"
	rows[0]["labels"] = nil
	if copy["rows"].([]map[string]any)[0]["labels"].(map[string]string)["id"] != "original" || copy["items"].([]Map)[0]["labels"].(map[string]string)["id"] != "original" {
		t.Fatalf("mutable alias in copy: %+v", copy)
	}
}
