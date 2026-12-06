package profile

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxPDFBytes caps PDF uploads at 5 MB.
	MaxPDFBytes = 5 << 20
	// MinExtractedChars enforces readable text after pdftotext extraction.
	MinExtractedChars = 100
	maxPDFTextBytes   = 4 << 20
	maxPDFStderrBytes = 16 << 10
	pdfExtractTimeout = 5 * time.Second
)

var pdfExtractSem = make(chan struct{}, 4)

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	rem := l.max - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	// Report full write so pdftotext does not fail on SIGPIPE/short-write.
	return len(p), nil
}

var (
	ErrPDFTooLarge             = errors.New("pdf exceeds 5 MB limit")
	ErrInvalidPDFMagic         = errors.New("file is not a valid PDF (missing %PDF- signature)")
	ErrPDFTooShort             = errors.New("extracted PDF text is under 100 characters; please paste plain text instead")
	ErrPDFExtractorUnavailable = errors.New("pdftotext binary is not installed; please paste plain text instead")
)

// ValidatePDFBytes enforces size and %PDF- magic-byte constraints.
func ValidatePDFBytes(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidPDFMagic
	}
	if len(data) > MaxPDFBytes {
		return ErrPDFTooLarge
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return ErrInvalidPDFMagic
	}
	return nil
}

// ExtractPDFText validates magic bytes and extracts text via pdftotext.
// It prefers -bbox-layout for geometric multi-column de-interleaving and falls back to -layout.
func ExtractPDFText(ctx context.Context, data []byte) (string, error) {
	if err := ValidatePDFBytes(data); err != nil {
		return "", err
	}
	if _, err := exec.LookPath("pdftotext"); err != nil {
		return "", ErrPDFExtractorUnavailable
	}

	select {
	case pdfExtractSem <- struct{}{}:
		defer func() { <-pdfExtractSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	if xmlBytes, err := runPDFToText(ctx, data, "-bbox-layout"); err == nil {
		if text, parseErr := ParseBBoxLayout(xmlBytes); parseErr == nil {
			if utf8.RuneCountInString(text) >= MinExtractedChars {
				return text, nil
			}
		}
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}

	rawLayout, err := runPDFToText(ctx, data, "-layout")
	if err != nil {
		return "", err
	}
	// Trim cleanly at UTF-8 rune boundaries in case limitBuffer capped at maxPDFTextBytes.
	for len(rawLayout) > 0 && !utf8.Valid(rawLayout) {
		rawLayout = rawLayout[:len(rawLayout)-1]
	}
	text := strings.TrimSpace(string(rawLayout))
	if utf8.RuneCountInString(text) < MinExtractedChars {
		return "", ErrPDFTooShort
	}
	return text, nil
}

func runPDFToText(ctx context.Context, data []byte, modeFlag string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, pdfExtractTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "pdftotext", modeFlag, "-", "-")
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Stdin = bytes.NewReader(data)
	stdout := &limitedBuffer{max: maxPDFTextBytes}
	stderr := &limitedBuffer{max: maxPDFStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("pdftotext timed out after %s", pdfExtractTimeout)
		}
		return nil, fmt.Errorf("pdftotext failed: %w (%s)", err, strings.TrimSpace(stderr.buf.String()))
	}
	return stdout.buf.Bytes(), nil
}

type bboxWord struct {
	XMin float64 `xml:"xMin,attr"`
	YMin float64 `xml:"yMin,attr"`
	XMax float64 `xml:"xMax,attr"`
	YMax float64 `xml:"yMax,attr"`
	Text string  `xml:",chardata"`
}

type bboxLine struct {
	XMin  float64    `xml:"xMin,attr"`
	YMin  float64    `xml:"yMin,attr"`
	XMax  float64    `xml:"xMax,attr"`
	YMax  float64    `xml:"yMax,attr"`
	Words []bboxWord `xml:"word"`
	Text  string
}

type bboxPage struct {
	Width  float64
	Height float64
	Lines  []bboxLine
}

// ParseBBoxLayout decodes Poppler's -bbox-layout XHTML output and geometrically
// de-interleaves two-column layouts (Left Column top-to-bottom, then Right Column).
func ParseBBoxLayout(xmlData []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(xmlData))
	dec.Strict = false

	var pages []bboxPage
	var curPage *bboxPage

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("decode bbox xml: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch strings.ToLower(se.Name.Local) {
		case "page":
			p := bboxPage{}
			for _, a := range se.Attr {
				switch {
				case strings.EqualFold(a.Name.Local, "width"):
					_, _ = fmt.Sscanf(a.Value, "%f", &p.Width)
				case strings.EqualFold(a.Name.Local, "height"):
					_, _ = fmt.Sscanf(a.Value, "%f", &p.Height)
				}
			}
			pages = append(pages, p)
			curPage = &pages[len(pages)-1]
		case "line":
			if curPage == nil {
				pages = append(pages, bboxPage{})
				curPage = &pages[0]
			}
			var ln bboxLine
			if err := dec.DecodeElement(&ln, &se); err != nil {
				return "", fmt.Errorf("decode bbox line: %w", err)
			}
			ln.Text = joinBBoxWords(ln.Words)
			if ln.Text != "" {
				curPage.Lines = append(curPage.Lines, ln)
			}
		}
	}

	if len(pages) == 0 {
		return "", errors.New("no pages found in bbox xml")
	}

	var out []string
	for _, p := range pages {
		if len(p.Lines) == 0 {
			continue
		}
		out = append(out, linearizePage(p)...)
	}
	return strings.TrimSpace(strings.Join(out, "\n")), nil
}

func joinBBoxWords(words []bboxWord) string {
	if len(words) == 0 {
		return ""
	}
	sort.SliceStable(words, func(i, j int) bool {
		return words[i].XMin < words[j].XMin
	})
	var b strings.Builder
	prevMax := -1.0
	for _, w := range words {
		t := strings.TrimSpace(w.Text)
		if t == "" {
			continue
		}
		if b.Len() > 0 {
			if prevMax >= 0 && (w.XMin-prevMax) > 18.0 {
				b.WriteString("   ")
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString(t)
		prevMax = w.XMax
	}
	return strings.TrimSpace(b.String())
}

func linearizePage(page bboxPage) []string {
	width := page.Width
	if width <= 0 {
		for _, ln := range page.Lines {
			if ln.XMax > width {
				width = ln.XMax
			}
		}
	}

	if gutterX, ok := detectTwoColumnGutter(page.Lines, width); ok {
		var header, left, right, footer []bboxLine
		minColY := math.MaxFloat64
		maxColY := -1.0

		var sideLines []bboxLine
		var spanLines []bboxLine
		for _, ln := range page.Lines {
			switch {
			case ln.XMax <= gutterX+2.0:
				left = append(left, ln)
				sideLines = append(sideLines, ln)
			case ln.XMin >= gutterX-2.0:
				right = append(right, ln)
				sideLines = append(sideLines, ln)
			default:
				spanLines = append(spanLines, ln)
			}
		}
		for _, ln := range sideLines {
			if ln.YMin < minColY {
				minColY = ln.YMin
			}
			if ln.YMax > maxColY {
				maxColY = ln.YMax
			}
		}
		headerCutoff := minColY + 32.0
		if page.Height > 0 && page.Height*0.20 > headerCutoff {
			headerCutoff = page.Height * 0.20
		}
		for _, ln := range spanLines {
			if ln.YMin <= headerCutoff {
				header = append(header, ln)
			} else if ln.YMin >= maxColY-2.0 {
				footer = append(footer, ln)
			} else {
				// Mid-page wide block (rare): place into left flow by y-order.
				left = append(left, ln)
			}
		}

		res := make([]string, 0, len(page.Lines))
		res = append(res, mergeSameBaselineLines(header)...)
		res = append(res, mergeSameBaselineLines(left)...)
		res = append(res, mergeSameBaselineLines(right)...)
		res = append(res, mergeSameBaselineLines(footer)...)
		return res
	}

	return mergeSameBaselineLines(page.Lines)
}

func detectTwoColumnGutter(lines []bboxLine, width float64) (float64, bool) {
	if len(lines) < 6 || width <= 0 {
		return 0, false
	}

	bestGutter := 0.0
	bestScore := -1
	bestMidDist := math.MaxFloat64

	for frac := 0.30; frac <= 0.64; frac += 0.02 {
		gx := width * frac
		leftCount, rightCount, spanCount := 0, 0, 0
		for _, ln := range lines {
			switch {
			case ln.XMax <= gx+2.0:
				leftCount++
			case ln.XMin >= gx-2.0:
				rightCount++
			default:
				spanCount++
			}
		}
		if leftCount < 3 || rightCount < 3 {
			continue
		}
		// Require columns to dominate spanning text (header/footer lines are fine).
		if spanCount > (leftCount+rightCount)/2 {
			continue
		}
		score := (leftCount + rightCount) - spanCount*3
		midDist := math.Abs(frac - 0.45)
		if score > bestScore || (score == bestScore && midDist < bestMidDist) {
			bestScore = score
			bestGutter = gx
			bestMidDist = midDist
		}
	}

	return bestGutter, bestScore > 0
}

func lineCenterY(ln bboxLine) float64 {
	if ln.YMax > ln.YMin {
		return (ln.YMin + ln.YMax) / 2.0
	}
	return ln.YMin
}

func mergeSameBaselineLines(lines []bboxLine) []string {
	if len(lines) == 0 {
		return nil
	}
	sorted := make([]bboxLine, len(lines))
	copy(sorted, lines)
	sort.SliceStable(sorted, func(i, j int) bool {
		ci := lineCenterY(sorted[i])
		cj := lineCenterY(sorted[j])
		if math.Abs(ci-cj) > 4.5 {
			return ci < cj
		}
		return sorted[i].XMin < sorted[j].XMin
	})

	var rows []string
	var cur strings.Builder
	curCenterY := lineCenterY(sorted[0])
	prevMax := -1.0

	for i, ln := range sorted {
		centerY := lineCenterY(ln)
		if i == 0 || math.Abs(centerY-curCenterY) > 4.5 {
			if cur.Len() > 0 {
				rows = append(rows, strings.TrimSpace(cur.String()))
				cur.Reset()
			}
			curCenterY = centerY
			prevMax = ln.XMax
			cur.WriteString(ln.Text)
			continue
		}
		if prevMax >= 0 && (ln.XMin-prevMax) > 15.0 {
			cur.WriteString("   ")
		} else {
			cur.WriteByte(' ')
		}
		cur.WriteString(ln.Text)
		if ln.XMax > prevMax {
			prevMax = ln.XMax
		}
	}
	if cur.Len() > 0 {
		rows = append(rows, strings.TrimSpace(cur.String()))
	}
	return rows
}
