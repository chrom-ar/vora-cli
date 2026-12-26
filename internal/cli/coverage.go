package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/chrom-ar/vora-cli/internal/api"
	"github.com/chrom-ar/vora-cli/internal/render"
)

// maxPaths is how many of the files a scan didn't review are listed.
const maxPaths = 20

func filesText(s *api.Scan) string {
	switch {
	case s.NothingToReview():
		return "none to review"
	case s.FilesCount == nil && s.Full:
		return "a full scan: every file"
	case s.FilesCount == nil:
		return ""
	case s.Full:
		return strconv.Itoa(*s.FilesCount) + " (a full scan: every file)"
	}
	return strconv.Itoa(*s.FilesCount)
}

func reviewedText(s *api.Scan) string {
	switch {
	case s.NothingToReview():
		return ""
	case s.Coverage != nil:
		return fmt.Sprintf("%d of %s", s.Coverage.Reviewed, plural(s.Coverage.Files, "file"))
	case s.Status == "scanned":
		return "not known"
	}
	return ""
}

func batchesText(b *api.Batches) string {
	if b == nil {
		return ""
	}
	text := fmt.Sprintf("%d of %d done", b.Done, b.Total)
	if b.Failed > 0 {
		text += fmt.Sprintf(", %d failed", b.Failed)
	}
	return text
}

// decideText is what still needs action, by severity; "" when the scan found
// nothing and nothing does.
func decideText(s *api.Scan) string {
	left := 0
	for _, n := range s.BySeverity {
		left += n
	}
	switch {
	case left > 0:
		return fmt.Sprintf("%d high, %d medium, %d low, %d info",
			s.BySeverity["high"], s.BySeverity["medium"], s.BySeverity["low"], s.BySeverity["info"])
	case s.FindingsCount > 0:
		return "none"
	}
	return ""
}

// notReviewed says what a finished scan left out, when it did.
func (a *app) notReviewed(s *api.Scan) {
	if !s.Incomplete() {
		return
	}
	var parts, paths []string
	if s.Coverage != nil {
		parts = append(parts, reviewedText(s)+" reviewed")
		paths = s.Coverage.NotReviewed
	}
	if s.Batches != nil && s.Batches.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d batches failed", s.Batches.Failed, s.Batches.Total))
	}
	a.out("Not everything was reviewed: %s.", strings.Join(parts, ", "))
	for _, path := range paths[:min(len(paths), maxPaths)] {
		a.out("  %s", render.Safe(path))
	}
	if more := len(paths) - maxPaths; more > 0 {
		a.out("  and %d more: vora scans show %s --json", more, render.Safe(s.ID))
	}
}
