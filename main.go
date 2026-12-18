// syllabus-cal reads one or more "Course Specification" PDFs (the ETEC/NCAAA
// T-104 template used in the sample files), pulls out the "Student(s)
// Assessment Activities" table for each course, and turns it into .ics
// calendar files — one per course
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	ics "github.com/arran4/golang-ical"
	"github.com/ledongthuc/pdf"
)

// ---------- data model ----------

type Activity struct {
	Name    string
	Weeks   []int // one entry per week number mentioned — "3,6,10" and "2-11" takes 2 and 11
	Percent float64
}

type Course struct {
	Code       string
	Title      string
	SourceFile string
	Activities []Activity
}

// ---------- regexes (validated against the 3 real sample PDFs) ----------

// label builds a pattern for a cover-page label such as "Course Title".
// The PDF extractor sometimes splits a word into separate text runs and
// puts spaces inside it ("Cours  e Tit  le"), so whitespace is allowed
// between any two letters, not only between words.
func label(words ...string) string {
	var parts []string
	for _, w := range words {
		letters := strings.Split(w, "")
		parts = append(parts, strings.Join(letters, `\s*`))
	}
	return strings.Join(parts, `\s*`)
}

var (
	// The title runs from "Course Title:" (or "Course Name:") up to the next
	// cover-page label. "Program" and the others need their colon, so a title
	// like "Programming Languages" isn't cut short.
	titleLabelRe = regexp.MustCompile(`(?i)` + label("Course") + `\s*(?:` + label("Title") + `|` + label("Name") + `)\s*:?`)
	nextLabelRe  = regexp.MustCompile(`(?i)` + label("Course", "Code") + `|(?:` + label("Program") + `|` + label("Department") + `|` +
		label("College") + `|` + label("Institution") + `|` + label("Version") + `)\s*:`)
	// Digits may be split by the extractor, e.g. "SENG   36 4" -> "SENG 364".
	codeRe = regexp.MustCompile(`(?i)` + label("Course", "Code") + `\s*:?\s*([A-Za-z](?:\s?[A-Za-z]){1,5})[\s-]*(\d(?:\s*\d){1,3})\b`)
	// Last-resort guess when the PDF text itself won't match (seen when a
	// different PDF text-extraction library/version reflows the header
	// differently): pull something code-shaped straight out of the filename,
	// e.g. "SENG-352-T104-..." or "SENG 352 - ..." -> "SENG 352".
	filenameCodeRe = regexp.MustCompile(`(?i)([A-Za-z]{2,6})[\s_-]*(\d{2,4})`)

	// Tolerant of "Student"/"Students", with/without the "D." prefix, and
	// missing periods (some of these PDFs mangle the leading "D." via
	// broken cross-references in the table of contents).
	sectionStartRe = regexp.MustCompile(`(?i)D\.?\s*Students?\s+Assessments?\s+Activities`)
	sectionEndRe   = regexp.MustCompile(`(?i)E\.?\s*Learning\s+Resources`)

	// A table row, e.g. "1.  Quiz-1 02 05%" or "2.  Assignments & Projects 2-11 15%"
	// or "1 Quizzes 3,6,10 10%". Extracted PDF text has no real newlines between
	// cells/rows, so this must anchor on the trailing "%" to find row boundaries.
	// A single space inside a week number is an extraction split ("1 4" = 14);
	// cells are separated by wider gaps. "Every Week" timing goes in week 1.
	rowRe = regexp.MustCompile(`(\d+)\.?\s+(.+?)\s+(\d+(?: \d+)*(?:\s*[,\-]\s*\d+(?: \d+)*)*|(?i:every\s+week))\s+(\d+(?:\.\d+)?)\s*%`)
)

// ---------- CLI ----------

func main() {
	dir := flag.String("dir", ".", "folder to scan recursively for syllabus PDFs")
	startStr := flag.String("start", "", "REQUIRED: calendar date of Week 1, YYYY-MM-DD (e.g. the first Sunday/Monday of the semester)")
	outDir := flag.String("out", "./calendars", "output folder for the generated .ics files")
	merge := flag.Bool("merge", false, "write ONE combined all-courses.ics (tagged with CATEGORIES) instead of one .ics per course")
	reminder := flag.Duration("reminder", 24*time.Hour, "VALARM reminder lead time before each event, e.g. 24h, 48h, 0 to disable")
	dumpText := flag.Bool("dump-text", false, "print the raw text each PDF library extracts (for debugging a parse failure) and exit without writing calendars")
	flag.Parse()

	if *dumpText {
		for _, file := range find(*dir, ".pdf") {
			text, err := readPdfText(file)
			if err != nil {
				fmt.Printf("=====%s: ERROR: %v=====\n", file, err)
				continue
			}
			fmt.Printf("=====%s=====\n%s\n\n", file, text)
		}
		return
	}

	if *startStr == "" {
		log.Fatal("--start is required, e.g. --start 2026-01-04 (the calendar date of Week 1, day 1)")
	}
	start, err := time.Parse("2006-01-02", *startStr)
	if err != nil {
		log.Fatalf("bad --start date %q: %v (want YYYY-MM-DD)", *startStr, err)
	}

	pdfFiles := find(*dir, ".pdf")
	if len(pdfFiles) == 0 {
		log.Fatalf("no PDF files found under %s", *dir)
	}

	var courses []Course
	for _, file := range pdfFiles {
		c, err := parseCourse(file)
		if err != nil {
			log.Printf("skipping %s: %v", file, err)
			continue
		}
		if len(c.Activities) == 0 {
			log.Printf("warning: %s parsed but no assessment rows were found", file)
		}
		courses = append(courses, c)
	}
	if len(courses) == 0 {
		log.Fatal("could not extract any course data from the given PDFs")
	}

	// Stable ordering => stable, repeatable color assignment across runs.
	sort.Slice(courses, func(i, j int) bool { return courses[i].Code < courses[j].Code })

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatalf("could not create output dir: %v", err)
	}

	if *merge {
		path := filepath.Join(*outDir, "all-courses.ics")
		if err := writeMergedCalendar(courses, start, *reminder, path); err != nil {
			log.Fatalf("writing %s: %v", path, err)
		}
		fmt.Printf("wrote %s (%d courses, tagged via CATEGORIES)\n", path, len(courses))
		return
	}

	for i, c := range courses {
		color := palette[i%len(palette)]
		path := filepath.Join(*outDir, courseFileStem(c.Code)+".ics")
		n, err := writeCourseCalendar(c, start, *reminder, color, path)
		if err != nil {
			log.Fatalf("writing %s: %v", path, err)
		}
		fmt.Printf("wrote %-14s %-30s color=%-10s (%d events)\n", path, c.Title, color.name, n)
	}
	fmt.Println(`
NOTE on colors: no mainstream calendar app (Google Calendar, Outlook,
Apple Calendar) reliably colors individual EVENTS from an .ics file — that
part of the RFC 7986 spec exists but is widely ignored in practice. Colors
*are* respected at the CALENDAR level, though. So each file above is its
own little calendar with a suggested color baked in (COLOR / X-APPLE-CALENDAR-COLOR
properties). To get different colors per course:
  - Apple Calendar: File > Import each .ics — it creates one calendar per
    file and picks up the suggested color.
  - Google Calendar / Outlook: create one calendar per course first (pick
    whatever color you like), then import the matching .ics INTO that
    calendar (Settings > Import & export lets you choose the destination).
Every event is also tagged with CATEGORIES=<course code> as a portable
fallback you can filter or color-map by in apps that support it.`)
}

// ---------- PDF discovery & parsing ----------

func find(root, ext string) []string {
	var matches []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ext) {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		log.Printf("warning: error walking %q: %v", root, err)
	}
	return matches
}

func readPdfText(path string) (string, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var buf bytes.Buffer
	b, err := r.GetPlainText()
	if err != nil {
		return "", err
	}
	if _, err := buf.ReadFrom(b); err != nil {
		return "", err
	}
	// Normalize all Unicode whitespace (NBSP etc.) to plain ASCII space so
	// regexes with \s behave predictably.
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, buf.String()), nil
}

func parseCourse(path string) (Course, error) {
	text, err := readPdfText(path)
	if err != nil {
		return Course{}, fmt.Errorf("reading pdf: %w", err)
	}

	c := Course{SourceFile: path}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))

	c.Title, c.Code = courseHeader(text)

	// Fall back to guessing the code from the filename before giving up
	// entirely — this is much more useful than dumping the whole filename
	// into every event.
	if c.Code == "" {
		if m := filenameCodeRe.FindStringSubmatch(base); len(m) == 3 {
			c.Code = strings.ToUpper(m[1]) + " " + m[2]
			log.Printf("%s: couldn't read the course code from the PDF text (got no match for %q) — guessed %q from the filename instead", path, codeRe.String(), c.Code)
		}
	}
	if c.Title == "" {
		if c.Code != "" {
			c.Title = c.Code
		} else {
			c.Title = base
		}
		log.Printf("%s: couldn't read the course title from the PDF text — using %q", path, c.Title)
	}
	if c.Code == "" {
		c.Code = c.Title
	}

	section, err := extractAssessmentSection(text)
	if err != nil {
		return c, err // still return the course metadata; caller logs the warning
	}

	c.Activities = parseRows(section)
	return c, nil
}

// courseHeader reads the course title and code from the cover page text;
// either is "" when not found.
func courseHeader(text string) (title, code string) {
	if loc := titleLabelRe.FindStringIndex(text); loc != nil {
		rest := text[loc[1]:]
		if end := nextLabelRe.FindStringIndex(rest); end != nil {
			title = strings.Join(strings.Fields(rest[:end[0]]), " ")
		}
		// Punctuation alone, or a run-on of the whole cover page, is not a title.
		if !strings.ContainsFunc(title, unicode.IsLetter) || len(title) > 150 {
			title = ""
		}
	}
	if m := codeRe.FindStringSubmatch(text); len(m) == 3 {
		code = strings.ToUpper(strings.Join(strings.Fields(m[1]), "")) + " " + strings.Join(strings.Fields(m[2]), "")
	}
	return title, code
}

// parseRows turns the assessment table text into activities.
func parseRows(section string) []Activity {
	var acts []Activity
	for _, m := range rowRe.FindAllStringSubmatch(section, -1) {
		name := strings.Join(strings.Fields(m[2]), " ") // collapse any internal multi-space runs
		weekSpec := strings.ReplaceAll(m[3], " ", "")
		if strings.HasPrefix(strings.ToLower(weekSpec), "every") {
			weekSpec = "1"
		}
		pct, _ := strconv.ParseFloat(m[4], 64)

		act := Activity{Name: name, Percent: pct}
		// Both "," and "-" separate discrete week numbers here, not a span:
		// "2-11" means week 2 AND week 11 (two separate deadlines), not an
		// 11-week-long window. Every event ends up a single day.
		for _, w := range strings.FieldsFunc(weekSpec, func(r rune) bool { return r == ',' || r == '-' }) {
			if n, err := strconv.Atoi(w); err == nil {
				act.Weeks = append(act.Weeks, n)
			}
		}
		if len(act.Weeks) > 0 {
			acts = append(acts, act)
		}
	}
	return acts
}

func extractAssessmentSection(text string) (string, error) {
	starts := sectionStartRe.FindAllStringIndex(text, -1)
	if len(starts) == 0 {
		return "", fmt.Errorf("assessment activities heading not found")
	}
	// The heading also appears in the table of contents; the real table is
	// under the LAST occurrence.
	start := starts[len(starts)-1][0]
	endLoc := sectionEndRe.FindStringIndex(text[start:])
	if endLoc == nil {
		return "", fmt.Errorf("end-of-section heading not found after assessment heading")
	}
	return text[start : start+endLoc[0]], nil
}

// ---------- date math ----------

// weekDate returns the calendar date for a given syllabus "week no", given
// the date of week 1. Because we always add whole weeks (multiples of 7
// days), every computed date lands on the same weekday as `start` — so if
// you want events to fall on, say, a Wednesday, just pass the Wednesday of
// week 1 as --start.
func weekDate(start time.Time, week int) time.Time {
	return start.AddDate(0, 0, (week-1)*7)
}

// icalDuration renders a negative RFC 5545 DURATION for a VALARM TRIGGER,
// e.g. 24h -> "-P1D", 90m -> "-PT1H30M", 45m -> "-PT45M". Avoids emitting
// zero-valued components, which some strict parsers balk at.
func icalDuration(d time.Duration) string {
	totalMinutes := int(d.Minutes())
	days := totalMinutes / (24 * 60)
	rem := totalMinutes % (24 * 60)
	hours := rem / 60
	minutes := rem % 60

	if hours == 0 && minutes == 0 {
		if days == 0 {
			days = 1 // never emit an empty/zero trigger
		}
		return fmt.Sprintf("-P%dD", days)
	}
	var b strings.Builder
	b.WriteString("-P")
	if days > 0 {
		fmt.Fprintf(&b, "%dD", days)
	}
	b.WriteString("T")
	if hours > 0 {
		fmt.Fprintf(&b, "%dH", hours)
	}
	if minutes > 0 {
		fmt.Fprintf(&b, "%dM", minutes)
	}
	return b.String()
}

// ---------- calendar building ----------

type courseColor struct {
	name string // CSS3 color name (RFC 7986 COLOR wants a name, not hex)
	hex  string // for X-APPLE-CALENDAR-COLOR / X-WR-CALENDAR-COLOR
}

var palette = []courseColor{
	{"tomato", "#FF6347"},
	{"royalblue", "#4169E1"},
	{"seagreen", "#2E8B57"},
	{"goldenrod", "#DAA520"},
	{"orchid", "#DA70D6"},
	{"darkorange", "#FF8C00"},
	{"teal", "#008080"},
	{"crimson", "#DC143C"},
	{"slateblue", "#6A5ACD"},
	{"olive", "#808000"},
}

func addAllDayCalendarColor(cal *ics.Calendar, c courseColor) {
	cal.SetColor(c.name) // RFC 7986 COLOR, CSS3 name
	cal.CalendarProperties = append(cal.CalendarProperties,
		ics.CalendarProperty{BaseProperty: ics.BaseProperty{IANAToken: "X-APPLE-CALENDAR-COLOR", Value: c.hex}},
		ics.CalendarProperty{BaseProperty: ics.BaseProperty{IANAToken: "X-WR-CALENDAR-COLOR", Value: c.hex}},
	)
}

// addActivityEvents adds one VEVENT per week mentioned in an assessment
// row. "3,6,10" and "2-11" both expand to a list of discrete single-day
// deadlines — a hyphen here is not a date range.
func addActivityEvents(cal *ics.Calendar, course Course, act Activity, start time.Time, reminder time.Duration, category string) {
	desc := fmt.Sprintf("%s (%s) — from %s", course.Title, course.Code, filepath.Base(course.SourceFile))

	addOne := func(summary string, day time.Time) {
		ev := cal.AddEvent(fmt.Sprintf("%s-%s-%s@syllabus-cal", course.Code, summary, day.Format("20060102")))
		ev.SetAllDayStartAt(day)
		ev.SetAllDayEndAt(day.AddDate(0, 0, 1)) // DTEND is exclusive for all-day events; every event is a single day
		ev.SetSummary(fmt.Sprintf("%s: %s", course.Code, summary))
		ev.SetDescription(desc)
		ev.AddProperty(ics.ComponentPropertyCategories, category)
		if reminder > 0 {
			alarm := ev.AddAlarm()
			alarm.SetTrigger(icalDuration(reminder))
			alarm.SetAction(ics.ActionDisplay)
			alarm.SetDescription(fmt.Sprintf("Reminder: %s — %s", course.Code, summary))
		}
	}

	if len(act.Weeks) > 1 {
		// Covers both "3,6,10" (three quizzes) and "2-11" (two deadlines,
		// weeks 2 and 11 — NOT a span covering every week in between).
		for i, w := range act.Weeks {
			summary := fmt.Sprintf("%s (%d/%d, %.0f%% total)", act.Name, i+1, len(act.Weeks), act.Percent)
			addOne(summary, weekDate(start, w))
		}
	} else {
		summary := fmt.Sprintf("%s (%.0f%%)", act.Name, act.Percent)
		addOne(summary, weekDate(start, act.Weeks[0]))
	}
}

func writeCourseCalendar(course Course, start time.Time, reminder time.Duration, color courseColor, path string) (int, error) {
	cal := ics.NewCalendarFor("syllabus-cal")
	cal.SetName(fmt.Sprintf("%s — %s", course.Code, course.Title))
	addAllDayCalendarColor(cal, color)
	for _, act := range course.Activities {
		addActivityEvents(cal, course, act, start, reminder, course.Code)
	}
	return len(cal.Components), writeFile(cal, path)
}

func writeMergedCalendar(courses []Course, start time.Time, reminder time.Duration, path string) error {
	cal := ics.NewCalendarFor("syllabus-cal")
	cal.SetName("All Courses — Assessment Deadlines")
	for i, course := range courses {
		for _, act := range course.Activities {
			addActivityEvents(cal, course, act, start, reminder, course.Code)
		}
		_ = palette[i%len(palette)] // colors aren't per-event here; see CLI note
	}
	return writeFile(cal, path)
}

func writeFile(cal *ics.Calendar, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// RFC 5545 requires CRLF line endings; the library defaults to bare LF
	// on Unix, so force it explicitly for a spec-compliant file.
	return cal.SerializeTo(f, ics.WithNewLineWindows)
}

func safeFileName(s string) string {
	s = strings.ReplaceAll(s, " ", "-")
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}

// courseFileStem produces a short "SENG-243" style filename stem. It looks
// for a course-code shape anywhere in the string and uses just that,
// instead of sanitizing the whole (possibly long/messy) course code —
// so the output filename stays short even if Code ever ends up carrying
// extra text.
func courseFileStem(code string) string {
	if m := filenameCodeRe.FindStringSubmatch(code); len(m) == 3 {
		return strings.ToUpper(m[1]) + "-" + m[2]
	}
	return safeFileName(code)
}
