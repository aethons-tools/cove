package usersecret

import (
	"os"
	"strings"
	"testing"
)

// TestCredentialsExampleLoads guards the credentials.yml example: the
// architecture book's usage/jam/credentials.md shows this same example, and it
// must parse through LoadFlat.
func TestCredentialsExampleLoads(t *testing.T) {
	const p = "testdata/credentials-example.yml"
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"minters:", "credentials:"} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("%s has no %s", p, key)
		}
	}
	if _, err := LoadFlat(p); err != nil {
		t.Fatal(err)
	}
}
