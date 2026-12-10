package ui

import (
	"context"
	"fmt"
	"strings"

	"twinfm/internal/gitstat"
)

// reviewQuestion is what a review asks by default; the user can change it
// before sending.
const reviewQuestion = "Review this change: bugs, edge cases it misses, security problems, and anything that reads wrong. Point to the lines; say what is fine too, briefly."

// unified writes the compared texts as a unified diff (3 lines of context).
func (v *diffView) unified() string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", v.l.title, v.r.title)
	const ctx = 3
	for i := 0; i < len(v.hunks); {
		// hunks closer than twice the context share one @@ block
		j := i
		for j+1 < len(v.hunks) && v.hunks[j+1].a0-v.hunks[j].a1 <= 2*ctx {
			j++
		}
		a0, b0 := max(0, v.hunks[i].a0-ctx), max(0, v.hunks[i].b0-ctx)
		a1, b1 := min(len(v.l.lines), v.hunks[j].a1+ctx), min(len(v.r.lines), v.hunks[j].b1+ctx)
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", a0+1, a1-a0, b0+1, b1-b0)
		ai := a0
		for k := i; k <= j; k++ {
			h := v.hunks[k]
			for ; ai < h.a0; ai++ {
				b.WriteString(" " + v.l.lines[ai] + "\n")
			}
			for x := h.a0; x < h.a1; x++ {
				b.WriteString("-" + v.l.lines[x] + "\n")
			}
			for x := h.b0; x < h.b1; x++ {
				b.WriteString("+" + v.r.lines[x] + "\n")
			}
			ai = h.a1
		}
		for ; ai < a1; ai++ {
			b.WriteString(" " + v.l.lines[ai] + "\n")
		}
		i = j + 1
	}
	return b.String()
}

// review asks Claude to review the compared change.
func (v *diffView) review() *askView {
	if len(v.hunks) == 0 {
		v.a.setStatusNote(tr("The two sides are the same: nothing to review"))
		return nil
	}
	patch := v.unified()
	if len(patch) > askFileMax {
		patch = patch[:askFileMax] + "\n(the rest of the diff is cut)\n"
	}
	if v.frame.maximized { // the conversation opens in the other panel
		v.frame.toggleMaximize()
	}
	ask := v.a.showAsk(tr("review"), "<diff>\n"+patch+"</diff>\n", tr("the differences between the two sides"))
	ask.input.SetText(tr(reviewQuestion))
	return ask
}

// gitReview asks Claude to review what the next commit would hold: the
// staged changes, or every change when nothing is staged.
func (a *App) gitReview() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	a.runQuick(tr("Reading…"), func() (func(), error) {
		ctx := context.Background()
		patch, err := gitstat.CommitDiff(ctx, st.Root, false)
		what := tr("the staged changes")
		if err == nil && strings.TrimSpace(patch) == "" {
			patch, err = gitstat.CommitDiff(ctx, st.Root, true)
			what = tr("every change not committed yet")
		}
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(patch) == "" {
			return func() { a.info(tr("Review"), tr("There are no changes to review.")) }, nil
		}
		if len(patch) > askTotalMax {
			patch = patch[:askTotalMax] + "\n(the rest of the diff is cut)\n"
		}
		return func() {
			ask := a.showAsk(tr("review"), "<diff>\n"+patch+"</diff>\n", what)
			ask.input.SetText(tr(reviewQuestion))
		}, nil
	})
}
