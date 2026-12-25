package tree

import (
	"fmt"
	"slices"
	"testing"
)

// bigPages is one page of n paragraphs, and the goal with them reversed
// (reverse) or each replaced by a new one.
func bigPages(n int, reverse bool) (base, goal Pages) {
	var blocks, want []*Node
	for i := range n {
		blocks = append(blocks, ps(fmt.Sprintf("n%d", i+1), fmt.Sprintf("para %d", i)))
		if reverse {
			want = append(want, ps(fmt.Sprintf("n%d", i+1), fmt.Sprintf("para %d", i)))
		} else {
			want = append(want, ps(fmt.Sprintf("n%d", n+i+1), fmt.Sprintf("new %d", i)))
		}
	}
	if reverse {
		slices.Reverse(want)
	}
	return pagesOf(pg("p1", "a.md", doc(blocks...))), pagesOf(pg("p1", "a.md", doc(want...)))
}

func benchmarkApply(b *testing.B, reverse bool) {
	base, goal := bigPages(4000, reverse)
	edits := Diff(base, goal)
	b.ResetTimer()
	for range b.N {
		if _, probs := Apply(base, edits); len(probs) > 0 {
			b.Fatal(probs[0])
		}
	}
}

func BenchmarkApplyReverse4k(b *testing.B) { benchmarkApply(b, true) }
func BenchmarkApplyReplace4k(b *testing.B) { benchmarkApply(b, false) }
