package inference

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// conn is the one connection of an operation. It logs statements as sqlx does:
// all of them when verbose, and a warning for each that takes a second.
type conn struct {
	*sql.Conn
	pool    *sql.DB
	log     io.Writer // nil discards
	verbose bool
}

const slowStatement = time.Second

func (c *conn) Close() {
	c.Conn.Close()
	c.pool.Close()
}

// exec runs what sqlx does not log.
func (c *conn) exec(text string) error {
	_, err := c.ExecContext(context.Background(), text)
	return err
}

// query runs every statement of text and returns their rows.
func (c *conn) query(text string, args ...any) ([][]any, error) {
	return c.run(false, text, args)
}

// first returns the first row, or nil when there is none.
func (c *conn) first(text string, args ...any) ([]any, error) {
	rows, err := c.run(true, text, args)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func (c *conn) run(first bool, text string, args []any) (rows [][]any, err error) {
	start := time.Now()
	var affected int64
	defer func() { c.trace(text, affected, len(rows), time.Since(start)) }()
	for _, statement := range statements(text) {
		if rows, err = c.collect(rows, first, statement, args); err != nil {
			return rows, err
		}
		if first && len(rows) > 0 {
			return rows, nil // sqlx stops here too, before counting changes
		}
		// Added up per statement, so a SELECT repeats the previous write's count.
		var changes int64
		if err = c.QueryRowContext(context.Background(), "SELECT changes()").Scan(&changes); err != nil {
			return rows, err
		}
		affected += changes
	}
	return rows, nil
}

// collect appends the statement's rows to into, or only one if first is set.
func (c *conn) collect(into [][]any, first bool, statement string, args []any) ([][]any, error) {
	rows, err := c.QueryContext(context.Background(), statement, args...)
	if err != nil {
		return into, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return into, err
	}
	for rows.Next() {
		row := make([]any, len(columns))
		cells := make([]any, len(columns))
		for i := range row {
			cells[i] = &row[i]
		}
		if err := rows.Scan(cells...); err != nil {
			return into, err
		}
		if into = append(into, row); first {
			break
		}
	}
	return into, rows.Err()
}

// statements splits this package's own scripts, because the driver reports the
// changes of the last statement only. Of the semicolons that do not end a
// statement it knows just those in a trigger body.
func statements(script string) []string {
	var out []string
	start := 0
	for i := range len(script) {
		if script[i] != ';' {
			continue
		}
		statement := script[start : i+1]
		if strings.Contains(statement, "\nBEGIN\n") && !strings.HasSuffix(statement, "\nEND;") {
			continue
		}
		out = append(out, statement)
		start = i + 1
	}
	if rest := script[start:]; strings.TrimSpace(rest) != "" {
		out = append(out, rest)
	}
	return out
}

// trace prints sqlx's log line. The values bound to a statement are not in it.
func (c *conn) trace(text string, affected int64, returned int, elapsed time.Duration) {
	slow := elapsed >= slowStatement
	if c.log == nil || !slow && !c.verbose {
		return
	}
	words := strings.Fields(text)
	summary, statement := strings.Join(words[:min(4, len(words))], " "), ""
	if summary != text {
		summary, statement = summary+" …", "\n\n"+text+"\n"
	}
	prefix, suffix := "# ", ""
	if slow {
		prefix, suffix = "warning: slow statement: execution time exceeded alert threshold ", " slow_threshold=1s"
	}
	fmt.Fprintf(c.log, "%ssummary=%q db.statement=%q rows_affected=%d rows_returned=%d elapsed=%s elapsed_secs=%s%s\n",
		prefix, summary, statement, affected, returned, rustDuration(elapsed), rustSeconds(elapsed), suffix)
}

// rustDuration is Rust's {:?} of a Duration, which never uses minutes.
func rustDuration(d time.Duration) string {
	if d < time.Minute {
		return d.String()
	}
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s"
}

// rustSeconds is Rust's {:?} of the seconds as an f64.
func rustSeconds(d time.Duration) string {
	if 0 < d && d < 100*time.Microsecond {
		return strings.Replace(strconv.FormatFloat(d.Seconds(), 'e', -1, 64), "e-0", "e-", 1)
	}
	text := strconv.FormatFloat(d.Seconds(), 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}
