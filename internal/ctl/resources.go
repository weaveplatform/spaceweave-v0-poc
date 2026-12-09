package ctl

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	opclient "github.com/weaveplatform/spaceweave/pkg/client/operator"
	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// errStreamDone stops readEvents early without being an error: the count
// was reached or the server sent its end event.
var errStreamDone = errors.New("stream done")

// errNoEnd is a stream that stopped without an end event: the connection
// broke, which the command reports rather than reconnecting.
var errNoEnd = errors.New("the stream stopped without an end event")

// mebibyte is the size of the MB the overlay shows; the CLI must divide by
// the same figure, or the two disagree by about 5%.
const mebibyte = 1 << 20

func resources(client clientFunc) *cobra.Command {
	var asJSON bool
	var count int
	cmd := command("resources", "Print the server's memory and CPU as they change (needs system.view)", 0,
		func(cmd *cobra.Command, _ []string) error {
			if count < 0 {
				return fmt.Errorf("%w: --count must be 0 or more", ErrUsage)
			}
			// The standard 30 s timeout lasts until the body is closed,
			// so it would cut every stream after 30 s.
			c, err := client(sdk.WithTimeout(sdk.CostStandard, 0))
			if err != nil {
				return err
			}
			printed := 0
			for {
				again, err := streamResources(cmd, c, asJSON, count, &printed)
				if err != nil {
					if cmd.Context().Err() != nil {
						return nil // Ctrl+C
					}
					return err
				}
				if !again {
					return nil
				}
			}
		})
	cmd.Flags().BoolVar(&asJSON, "json", false, "print each reading's JSON on one line")
	cmd.Flags().IntVar(&count, "count", 0, "stop after this many readings in total; 0 is until Ctrl+C")
	return cmd
}

// streamResources reads one stream, and reports whether to open another.
func streamResources(cmd *cobra.Command, c *sdk.Client, asJSON bool, count int, printed *int) (bool, error) {
	resp, err := c.Operator.StreamRuntimeResources(cmd.Context())
	if err != nil {
		return false, fmt.Errorf("read resources: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only stream
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return false, fmt.Errorf("read resources: %w", err)
		}
		return false, checked(resp, body)
	}
	reconnect := false
	err = readEvents(resp.Body, func(event, data string) error {
		switch event {
		case "reading":
			var r opclient.RuntimeReading
			if err := json.Unmarshal([]byte(data), &r); err != nil {
				return fmt.Errorf("reading: %w", err)
			}
			line := data
			if !asJSON {
				line = formatReading(r, time.Local)
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
				return fmt.Errorf("write output: %w", err)
			}
			*printed++
			if count > 0 && *printed >= count {
				return errStreamDone
			}
		case "end":
			var end opclient.RuntimeStreamEnd
			if err := json.Unmarshal([]byte(data), &end); err != nil {
				return fmt.Errorf("end: %w", err)
			}
			reconnect = end.Reason == opclient.TimeLimit
			return errStreamDone
		}
		return nil
	})
	switch {
	case errors.Is(err, errStreamDone):
		return reconnect, nil
	case err == nil:
		err = errNoEnd
	}
	return false, fmt.Errorf("read resources: %w", err)
}

// readEvents calls on with each Server-Sent Event's name and data, and
// returns on's first error, the reader's, or nil at the end of r. A line
// scanner, not fixed reads, so a line split across reads arrives whole.
func readEvents(r io.Reader, on func(event, data string) error) error {
	scanner := bufio.NewScanner(r)
	event := ""
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(data) > 0 {
				if err := on(event, strings.Join(data, "\n")); err != nil {
					return err
				}
			}
			event, data = "", nil
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			data = append(data, value)
		}
		// id, retry and comments (an empty field) say nothing the CLI uses.
	}
	return scanner.Err() //nolint:wrapcheck // the caller names the stream
}

// formatReading is one reading in the overlay's words, its time in loc.
func formatReading(r opclient.RuntimeReading, loc *time.Location) string {
	var b strings.Builder
	b.WriteString(r.At.In(loc).Format("15:04:05"))
	b.WriteString("  memory ")
	if r.Memory.InUse != nil {
		b.WriteString(megabytes(*r.Memory.InUse) + " MB in RAM")
	} else {
		b.WriteString(megabytes(r.Memory.FromSystem) + " MB from the system")
	}
	if c := r.Container; c != nil {
		if c.MemoryLimit != nil {
			fmt.Fprintf(&b, ", container %s of %s MB", megabytes(c.MemoryUsed), megabytes(*c.MemoryLimit))
		} else {
			fmt.Fprintf(&b, ", container %s MB, no limit", megabytes(c.MemoryUsed))
		}
	}
	fmt.Fprintf(&b, "  data %s MB", megabytes(r.Memory.ForData))
	cpu := "–"
	if r.Cpu.Percent != nil {
		cpu = strconv.FormatFloat(float64(*r.Cpu.Percent), 'f', 1, 32) + "%"
	}
	fmt.Fprintf(&b, "  CPU %s of %d cores", cpu, r.Cpu.Cores)
	fmt.Fprintf(&b, "  tasks %d  clean-ups %d (last %s ms)", r.Tasks, r.Cleanup.Runs,
		strconv.FormatFloat(float64(r.Cleanup.LastPauseMs), 'f', 1, 32))
	return b.String()
}

// megabytes is bytes in whole MB with thousands separators, as 11,950.
func megabytes(bytes int64) string {
	digits := strconv.FormatInt(int64(math.Round(float64(bytes)/mebibyte)), 10)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}
