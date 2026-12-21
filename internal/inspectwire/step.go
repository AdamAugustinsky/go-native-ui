package inspectwire

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseStep reads a step from the words of a command line: the action, then
// what it needs (`click Button Add`, `scroll List "" -120`). nth, n and ms are
// the step's Nth, N and Ms.
func ParseStep(w []string, nth, n int, ms int64) (Step, error) {
	s := Step{Action: strings.ReplaceAll(w[0], "-", "_"), Nth: nth, N: n, Ms: ms}
	args := w[1:]
	need := func(k int, what string) error {
		if len(args) < k {
			return fmt.Errorf("%s needs %s", s.Action, what)
		}
		if len(args) > k {
			return fmt.Errorf("%s: unexpected %q after %s (quote a name with spaces)", s.Action, args[k], what)
		}
		return nil
	}
	switch s.Action {
	case ActClick, ActDoubleClick, ActRightClick, ActMove,
		ActFocus, ActWaitFor, ActWaitGone:
		if len(args) == 1 {
			args = append(args, "")
		}
		if err := need(2, "a role and a name"); err != nil {
			return s, err
		}
		s.Role, s.Name = args[0], args[1]
	case ActType:
		if err := need(1, "the text to type"); err != nil {
			return s, err
		}
		s.Text = args[0]
	case ActKey:
		if err := need(1, "a key, like enter or cmd+shift+n"); err != nil {
			return s, err
		}
		s.Key = args[0]
	case ActScroll:
		if err := need(3, "a role, a name and dy"); err != nil {
			return s, err
		}
		dy, err := strconv.ParseFloat(args[2], 32)
		if err != nil {
			return s, fmt.Errorf("scroll: dy %q is not a number", args[2])
		}
		s.Role, s.Name, s.Dy = args[0], args[1], float32(dy)
	case ActSettle:
		if err := need(0, "nothing"); err != nil {
			return s, err
		}
	default:
		return s, fmt.Errorf("unknown action %q; use click, double_click, right_click, move, focus, type, key, scroll, wait_for, wait_gone or settle", w[0])
	}
	return s, nil
}
