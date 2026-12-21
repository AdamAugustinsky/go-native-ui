package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gonativeui/internal/inspectwire"
)

// line is one step of a session, after its repeats are written out.
type line struct {
	n      int // in the file, from 1
	text   string
	step   inspectwire.Step
	sleep  time.Duration
	sample string
}

// maxLines bounds a session with its repeats written out.
const maxLines = 100_000

// parseSession reads a session (the command's documentation has the format).
func parseSession(src string) ([]line, error) {
	type loop struct{ from, times, n int }
	var out []line
	var loops []loop
	for i, text := range strings.Split(src, "\n") {
		fail := func(err error) error {
			return fmt.Errorf("session line %d (%s): %w", i+1, strings.TrimSpace(text), err)
		}
		w, err := words(text)
		if err != nil {
			return nil, fail(err)
		}
		if len(w) == 0 {
			continue
		}
		l := line{n: i + 1, text: strings.TrimSpace(text)}
		arg := func() (string, error) {
			if len(w) != 2 {
				return "", fmt.Errorf("%s takes one argument", w[0])
			}
			return w[1], nil
		}
		switch w[0] {
		case "repeat":
			a, err := arg()
			if err != nil {
				return nil, fail(err)
			}
			n, err := strconv.Atoi(a)
			if err != nil || n < 1 {
				return nil, fail(fmt.Errorf("repeat %q: want a count from 1", a))
			}
			loops = append(loops, loop{len(out), n, i + 1})
			continue
		case "end":
			if len(loops) == 0 {
				return nil, fail(errors.New("end without repeat"))
			}
			p := loops[len(loops)-1]
			loops = loops[:len(loops)-1]
			body := out[p.from:len(out):len(out)]
			if len(out)+len(body)*(p.times-1) > maxLines {
				return nil, fail(fmt.Errorf("more than %d steps", maxLines))
			}
			for range p.times - 1 {
				out = append(out, body...)
			}
			continue
		case "sleep":
			a, err := arg()
			if err == nil {
				l.sleep, err = time.ParseDuration(a)
			}
			if err != nil {
				return nil, fail(err)
			}
		case "sample":
			if l.sample, err = arg(); err != nil {
				return nil, fail(err)
			}
		default:
			n := 0
			if len(w) > 2 && w[len(w)-2] == "x" {
				if n, err = strconv.Atoi(w[len(w)-1]); err != nil {
					return nil, fail(err)
				}
				w = w[:len(w)-2]
			}
			if l.step, err = inspectwire.ParseStep(w, 0, n, 0); err != nil {
				return nil, fail(err)
			}
		}
		out = append(out, l)
	}
	if len(loops) > 0 {
		return nil, fmt.Errorf("session line %d: repeat without end", loops[len(loops)-1].n)
	}
	return out, nil
}

// words splits a line at spaces; "quoted words" may hold spaces and # starts
// a comment.
func words(s string) ([]string, error) {
	var w []string
	for {
		s = strings.TrimLeft(s, " \t\r")
		if s == "" || s[0] == '#' {
			return w, nil
		}
		if s[0] == '"' {
			q, err := strconv.QuotedPrefix(s)
			if err != nil {
				return nil, errors.New("a quote is not closed")
			}
			u, err := strconv.Unquote(q)
			if err != nil {
				return nil, err
			}
			w, s = append(w, u), s[len(q):]
			continue
		}
		n := strings.IndexAny(s, " \t\r")
		if n < 0 {
			n = len(s)
		}
		w, s = append(w, s[:n]), s[n:]
	}
}
