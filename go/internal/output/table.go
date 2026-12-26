package output

import "strings"

// Table renders rows as tabled's sharp style does: the first row is the
// header, only it is followed by a separator, cells are left-aligned with one
// space of padding, and a cell with newlines spans several lines. The result
// has no trailing newline.
func Table(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			for line := range strings.SplitSeq(cell, "\n") {
				widths[i] = max(widths[i], Width(line))
			}
		}
	}

	var b strings.Builder
	rule := func(left, mid, right string) {
		b.WriteString(left)
		for i, w := range widths {
			if i > 0 {
				b.WriteString(mid)
			}
			b.WriteString(strings.Repeat("─", w+2))
		}
		b.WriteString(right)
	}
	rule("┌", "┬", "┐")
	for n, row := range rows {
		if n == 1 {
			b.WriteByte('\n')
			rule("├", "┼", "┤")
		}
		cells := make([][]string, len(row))
		height := 1
		for i, cell := range row {
			cells[i] = strings.Split(cell, "\n")
			height = max(height, len(cells[i]))
		}
		for l := range height {
			b.WriteString("\n│")
			for i := range row {
				line := ""
				if l < len(cells[i]) {
					line = cells[i][l]
				}
				b.WriteString(" " + line + strings.Repeat(" ", widths[i]-Width(line)) + " │")
			}
		}
	}
	b.WriteByte('\n')
	// tabled draws the header rule in the bottom's place when there are no rows.
	if len(rows) == 1 {
		rule("├", "┼", "┤")
	} else {
		rule("└", "┴", "┘")
	}
	return b.String()
}
