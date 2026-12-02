package reader

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/hadden-me/learnoo/internal/i18n"
)

// Pure helpers; database-backed behaviour is tested through the server
// handler in internal/server/reader_test.go.

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/learn":              "/learn",
		"/learn/lessons/0a-b": "/learn/lessons/0a-b",
		"":                    "/learn",
		"/":                   "/learn",
		"//evil.test/learn":   "/learn",
		"https://evil.test":   "/learn",
		"/learnx":             "/learn",
		"/learn/":             "/learn",
		"/learn//x":           "/learn",
		"/learn/../api":       "/learn",
		"/learn/./x":          "/learn",
		"/learn?q=1":          "/learn",
		`/learn\evil`:         "/learn",
		"/api/auth/session":   "/learn",
		"/learn/%2e%2e":       "/learn",
		"/studio":             "/studio",
		"/studio/lessons/12":  "/studio/lessons/12",
		"/studio/":            "/learn",
		"/studiox":            "/learn",
		"/studio/../api":      "/learn",
		"/studio//evil.test":  "/learn",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeQuery(t *testing.T) {
	for in, want := range map[string]struct {
		q  string
		ok bool
	}{
		"  Équations  du\tsecond ": {"Équations du second", true},
		"a":                        {"a", false},
		" a ":                      {"a", false},
		"ab":                       {"ab", true},
		"a\x00b":                   {"ab", true},
		strings.Repeat("é", 100):   {strings.Repeat("é", 100), true},
		strings.Repeat("é", 101):   {strings.Repeat("é", 101), false},
		"\xff\xfe":                 {"", false},
		"% _":                      {"% _", true},
	} {
		q, ok := NormalizeQuery(in)
		if q != want.q || ok != want.ok {
			t.Errorf("NormalizeQuery(%q) = %q, %v; want %q, %v", in, q, ok, want.q, want.ok)
		}
	}
}

func TestValidPublicIDAndDir(t *testing.T) {
	for id, ok := range map[string]bool{
		"0b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d10": true,
		"0B6B1F8E-3C1A-4C55-9A51-2F1A0C9E7D10": false,
		"0b6b1f8e3c1a4c559a512f1a0c9e7d10":     false,
		"0b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d1":  false,
		"' OR 1=1 --":                          false,
	} {
		if ValidPublicID(id) != ok {
			t.Errorf("ValidPublicID(%q) != %v", id, ok)
		}
	}
	if Dir("ar") != "rtl" || Dir("fr") != "ltr" || Dir("") != "ltr" {
		t.Error("Dir")
	}
}

func TestTemplatesParse(t *testing.T) {
	h := New(Config{})
	for _, name := range []string{"login", "invite", "dashboard", "subject", "lesson", "search", "error"} {
		for _, l := range i18n.Locales {
			if p := h.pages[name][l]; p == nil || p.Lookup("layout") == nil || p.Lookup("content") == nil {
				t.Errorf("page %s (%s) incomplete", name, l)
			}
		}
	}
}

func TestLessonAndCourseStepCreditReviewDateTemplates(t *testing.T) {
	h := New(Config{})
	when := time.Date(2025, time.January, 1, 14, 0, 0, 0, time.UTC)

	lessonWithDate := lessonData{
		Lesson: Lesson{
			LessonSummary: LessonSummary{PublicID: "0b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d10", Language: "fr", SubjectCode: "test-math"},
			AuthorName:    "TEST Autrice",
			ReviewerName:  "TEST Relecteur",
			ReviewedAt:    &when,
		},
	}
	for _, tc := range []struct {
		locale i18n.Locale
		want   string
	}{
		{i18n.FR, `Relue le <time class="reviewed-date" datetime="2025-01-01">1er janvier 2025</time>`},
		{i18n.AR, `رُوجع في <time class="reviewed-date" datetime="2025-01-01">1 جانفي 2025</time>`},
	} {
		var buf bytes.Buffer
		if err := h.pages["lesson"][tc.locale].ExecuteTemplate(&buf, "content", view{Data: lessonWithDate}); err != nil {
			t.Fatalf("render lesson (%s): %v", tc.locale, err)
		}
		if !strings.Contains(buf.String(), tc.want) {
			t.Errorf("lesson (%s) missing %q in:\n%s", tc.locale, tc.want, buf.String())
		}
	}

	// Without ReviewedAt, no review date phrase is rendered.
	lessonNoDate := lessonWithDate
	lessonNoDate.ReviewedAt = nil
	var buf bytes.Buffer
	if err := h.pages["lesson"][i18n.FR].ExecuteTemplate(&buf, "content", view{Data: lessonNoDate}); err != nil {
		t.Fatalf("render lesson without date: %v", err)
	}
	if strings.Contains(buf.String(), "Relue le") || strings.Contains(buf.String(), "reviewed-date") {
		t.Errorf("lesson without date unexpectedly rendered review date:\n%s", buf.String())
	}

	// Course step renders the pinned revision's review date too.
	stepData := courseStepData{
		CourseStep: CourseStep{
			Course:       Course{CourseSummary: CourseSummary{PublicID: "1b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d10", Title: "TEST Cours", Language: "fr"}, StepCount: 1},
			Step:         OutlineStep{Title: "TEST Étape", LessonPublicID: "0b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d10", Readable: true},
			Module:       "TEST Module",
			AuthorName:   "TEST Autrice",
			ReviewerName: "TEST Relecteur",
			ReviewedAt:   &when,
		},
	}
	buf.Reset()
	if err := h.pages["course_step"][i18n.FR].ExecuteTemplate(&buf, "content", view{Data: stepData}); err != nil {
		t.Fatalf("render course_step: %v", err)
	}
	wantStep := `Relue le <time class="reviewed-date" datetime="2025-01-01">1er janvier 2025</time>`
	if !strings.Contains(buf.String(), wantStep) {
		t.Errorf("course_step missing %q in:\n%s", wantStep, buf.String())
	}
}
