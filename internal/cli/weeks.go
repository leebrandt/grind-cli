package cli

import (
	"fmt"
	"strconv"

	"github.com/leebrandt/grind/internal/grinderr"
)

// parseWeeks turns the -w/--weeks value into a count of weeks back. Any whole
// number is accepted; the sign is ignored, because "weeks back" is already a
// direction and -3 and 3 name the same week. command is the command name used
// in the example, so the error tells the user how to fix the command they
// actually typed.
func parseWeeks(raw, command string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, grinderr.NewUser(fmt.Sprintf(
			"Invalid value for -w/--weeks: %q. Pass a whole number of weeks to look back — for example: grind %s -w 1",
			raw, command))
	}
	if n < 0 {
		n = -n
	}
	return n, nil
}
