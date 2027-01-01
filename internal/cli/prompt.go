package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/AMI2080/zspr/internal/auth"
)

// prompter asks questions. Only one can read from an input, because it reads ahead.
type prompter struct {
	ctx   context.Context
	out   io.Writer
	lines chan string // Closed at the end of the input.
}

func newPrompter(ctx context.Context, in io.Reader, out io.Writer) *prompter {
	p := &prompter{ctx, out, make(chan string)}
	// Reading cannot be cancelled, so it must not block the questions.
	go func() {
		defer close(p.lines)
		for reader := bufio.NewReader(in); ; {
			text, err := reader.ReadString('\n')
			if text != "" {
				select {
				case p.lines <- text:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return p
}

// ask repeats the question until accept returns true. ok is false if the input
// ends first.
func (p *prompter) ask(question string, accept func(answer string) bool) (ok bool, err error) {
	for {
		fmt.Fprint(p.out, question)
		select {
		case <-p.ctx.Done():
			return false, p.ctx.Err()
		case text, more := <-p.lines:
			if !more {
				fmt.Fprintln(p.out)
				// On Windows, Ctrl+C also ends the input, just before it cancels ctx.
				return false, sleep(p.ctx, 200*time.Millisecond)
			}
			if accept(strings.ToLower(strings.TrimSpace(text))) {
				return true, nil
			}
		}
	}
}

// dataCenter returns the code that the user chooses, or "" if there is no
// answer to read.
func (p *prompter) dataCenter(list auth.DataCenters) (code string, err error) {
	fmt.Fprint(p.out, "Which address do you see in the browser when you use Zoho?\n\n")
	for i, dc := range list {
		fmt.Fprintf(p.out, "  %2d. %-14s %s\n", i+1, dc.Domain(), dc.Name)
	}
	fmt.Fprintln(p.out)
	ok, err := p.ask(fmt.Sprintf("Enter a number from 1 to %d: ", len(list)), func(answer string) bool {
		code = matchDataCenter(list, answer)
		return code != ""
	})
	if ok {
		fmt.Fprintln(p.out)
	}
	return code, err
}

// matchDataCenter accepts a number in the list, a code, or a domain.
func matchDataCenter(list auth.DataCenters, answer string) string {
	for i, dc := range list {
		if answer == strconv.Itoa(i+1) || answer == dc.Code || answer == dc.Domain() {
			return dc.Code
		}
	}
	return ""
}

// permissions asks for details only if the user needs more than the default.
func (p *prompter) permissions() (chosen auth.Permissions, err error) {
	fmt.Fprint(p.out, "zspr can read, create, and change projects, sprints, items, and releases.\n"+
		"It cannot delete anything.\n\n")
	more, err := p.yes("Do you need more permissions?")
	if err != nil || !more {
		return chosen, err
	}
	for _, q := range []struct {
		text   string
		answer *bool
	}{
		{"Tests and objectives (OKRs)?", &chosen.Tests},
		{"Everything else, such as epics, timesheets, meetings, expenses, users, and webhooks?", &chosen.Other},
		{"Delete data in all the parts you chose, including projects and items?", &chosen.Delete},
	} {
		if *q.answer, err = p.yes(q.text); err != nil {
			return chosen, err
		}
	}
	return chosen, nil
}

// yes reports whether the user agrees. An empty or missing answer means no.
func (p *prompter) yes(question string) (agreed bool, err error) {
	_, err = p.ask(question+" [y/N] ", func(answer string) bool {
		agreed = answer == "y" || answer == "yes"
		return agreed || answer == "" || answer == "n" || answer == "no"
	})
	return agreed, err
}
