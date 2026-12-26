package tree

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestEditNavJSON(t *testing.T) {
	e := Edit{Op: OpNav, Book: "help", Nav: []NavEntry{{Page: "p1", Title: "Start", Children: []NavEntry{{URL: "https://x"}}}}}
	const want = `{"op":"nav","book":"help","nav":[{"page":"p1","title":"Start","children":[{"url":"https://x"}]}]}`
	got, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("marshal = %s; want %s", got, want)
	}
	var back Edit
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, e) {
		t.Fatalf("round trip = %+v; want %+v", back, e)
	}
}
