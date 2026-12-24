package tree

// maxLCSCells bounds lcs's table: about 32 MB.
const maxLCSCells = 1 << 22

// lcs returns the pairs of indexes of a longest common subsequence of a
// and b, in order.
//
// The table is only for what lies between the start and the end a and b
// share; the pairs are the same as a full table's. The walk matches the
// shared start as it goes. Past the start of the shared end, in a or b, the
// full table's walk skips blocks of the one with more left until two are
// equal (what is left of the shorter is then a suffix of the longer), which
// needs no table. When the table would have more than maxLCSCells cells,
// lcs pairs only the shared start and end.
func lcs(a, b []string) [][2]int {
	n, m := len(a), len(b)
	head := 0
	for head < n && head < m && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < n-head && tail < m-head && a[n-1-tail] == b[m-1-tail] {
		tail++
	}
	// table[i][j] is the length of an LCS of a[head+i:n-tail] and
	// b[head+j:m-tail]; the full table's is that plus tail.
	rows, cols := n-tail-head, m-tail-head
	if rows > 0 && cols > maxLCSCells/rows {
		// Too big a table: the blocks between replace each other whole.
		out := make([][2]int, 0, head+tail)
		for i := range head {
			out = append(out, [2]int{i, i})
		}
		for k := range tail {
			out = append(out, [2]int{n - tail + k, m - tail + k})
		}
		return out
	}
	table := make([][]int, rows+1)
	for i := range table {
		table[i] = make([]int, cols+1)
	}
	for i := rows - 1; i >= 0; i-- {
		for j := cols - 1; j >= 0; j-- {
			if a[head+i] == b[head+j] {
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
		case i >= n-tail || j >= m-tail:
			if n-i > m-j {
				i++
			} else {
				j++
			}
		case table[i+1-head][j-head] >= table[i-head][j+1-head]:
			i++
		default:
			j++
		}
	}
	return out
}
