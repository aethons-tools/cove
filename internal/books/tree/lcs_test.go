package tree

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestLCS(t *testing.T) {
	got := lcs(strings.Split("abcbdab", ""), strings.Split("bdcaba", ""))
	if len(got) != 4 {
		t.Errorf("lcs %v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i][0] <= got[i-1][0] || got[i][1] <= got[i-1][1] {
			t.Errorf("lcs %v isn't in order", got)
		}
	}
}

// lcsFull is lcs by a full table, as it was before it left out the start
// and end a and b share.
func lcsFull(a, b []string) [][2]int {
	n, m := len(a), len(b)
	table := make([][]int, n+1)
	for i := range table {
		table[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else {
				table[i][j] = max(table[i+1][j], table[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i++
			j++
		case table[i+1][j] >= table[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

// Leaving out the shared start and end gives the same pairs as the full
// table, including where its walk matches into the shared end early.
func TestLCSIsTheFullTables(t *testing.T) {
	cases := [][2]string{
		{"zx", "xwx"}, {"yx", "xyx"}, {"xyx", "xy"}, {"abcbdab", "bdcaba"},
		{"", "abc"}, {"abc", ""}, {"abc", "abc"}, {"aab", "ab"}, {"abab", "baba"},
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		word := func() string {
			s := make([]byte, rng.IntN(9))
			for i := range s {
				s[i] = "abc"[rng.IntN(3)]
			}
			return string(s)
		}
		start, end := word(), word()
		cases = append(cases, [2]string{start + word() + end, start + word() + end})
	}
	for _, c := range cases {
		a, b := strings.Split(c[0], ""), strings.Split(c[1], "")
		if c[0] == "" {
			a = nil
		}
		if c[1] == "" {
			b = nil
		}
		if got, want := lcs(a, b), lcsFull(a, b); !reflect.DeepEqual(got, want) {
			t.Errorf("lcs(%q, %q) = %v, want %v", c[0], c[1], got, want)
		}
	}
}

// Long lists that differ only in the middle cost no full table.
func TestLCSOfLongListsThatShareTheirEndsIsCheap(t *testing.T) {
	a := make([]string, 100000)
	for i := range a {
		a[i] = strconv.Itoa(i)
	}
	b := slices.Clone(a)
	b[50000] = "changed"
	var got [][2]int
	allocs := testing.AllocsPerRun(1, func() { got = lcs(a, a) })
	if len(got) != len(a) || got[len(a)-1] != [2]int{len(a) - 1, len(a) - 1} {
		t.Errorf("lcs of a list with itself has %d pairs", len(got))
	}
	if allocs > 100 {
		t.Errorf("lcs of a list with itself made %v allocations", allocs)
	}
	got = lcs(a, b)
	if len(got) != len(a)-1 || got[50000] != [2]int{50001, 50001} {
		t.Errorf("lcs of lists one block apart has %d pairs", len(got))
	}
}

// Long lists that differ throughout their middle cost no table past
// maxLCSCells: the middle is replaced whole.
func TestLCSOfLongListsThatDifferIsBounded(t *testing.T) {
	a := []string{"start"}
	b := []string{"start"}
	for i := range 2000 {
		a = append(a, strconv.Itoa(i))
		b = append(b, "new"+strconv.Itoa(i), strconv.Itoa(i))
	}
	a, b = append(a, "end"), append(b, "new", "end")
	want := [][2]int{{0, 0}, {len(a) - 1, len(b) - 1}}
	if got := lcs(a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("lcs = %d pairs, want %v", len(got), want)
	}
}

// On cove's own books, converted to marks, a page op with each request's
// view of a page it changes changes nothing; with a block of that view
// edited, the request's view afterwards is the text written, or the op is
