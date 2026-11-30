package main

import (
	"bytes"
	"html/template"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCalendarMonthGrid(t *testing.T) {
	first := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	rows := calendarGrid(first, first, first, 1, nil)
	if len(rows) != 6 {
		t.Fatalf("November 2026 should cover 6 rows, got %d", len(rows))
	}
	if rows[0][0].Date != "2026-10-26" || rows[5][6].Date != "2026-12-06" {
		t.Fatalf("unexpected grid edges: %s %s", rows[0][0].Date, rows[5][6].Date)
	}
	if !rows[0][6].IsToday || !rows[0][6].IsCurrentMonth {
		t.Fatal("today/this month not marked")
	}
}
func TestCalendarWeekStart(t *testing.T) {
	date := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) // Sunday
	if got := calendarISO(calendarWeekStart(date, 1)); got != "2026-10-26" {
		t.Fatal(got)
	}
	if got := calendarISO(calendarWeekStart(date, 0)); got != "2026-11-01" {
		t.Fatal(got)
	}
}
func TestCalendarFormValidation(t *testing.T) {
	base := url.Values{
		"title": {"Встреча"}, "start_date": {"2026-11-06"}, "end_date": {"2026-11-06"},
		"start_time": {"10:00"}, "end_time": {"11:00"}, "color": {"violet"}, "reminder": {"none"},
	}
	parse := func(v url.Values) (calendarForm, error) {
		r := httptest.NewRequest("POST", "/calendar/events", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		_ = r.ParseForm()
		return parseCalendarForm(r)
	}
	f, err := parse(base)
	if err != nil || f.AllDay || f.Title != "Встреча" {
		t.Fatalf("valid form: %+v %v", f, err)
	}
	base.Set("end_time", "09:00")
	if _, err := parse(base); err == nil {
		t.Fatal("must reject negative duration")
	}
	base.Set("all_day", "on")
	f, err = parse(base)
	if err != nil || f.StartTime != "" || f.EndTime != "" {
		t.Fatalf("all-day normalization: %+v %v", f, err)
	}
	base.Add("share_user_id", "8")
	base.Add("share_user_id", "8")
	f, err = parse(base)
	if err != nil || len(f.SharedWith) != 1 {
		t.Fatalf("duplicate shares: %+v %v", f, err)
	}
}
func TestCalendarEventSpanningDays(t *testing.T) {
	e := calendarEvent{StartDate: "2026-11-06", EndDate: "2026-11-08", AllDay: true}
	date := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	if len(calendarDayEvents(date, []calendarEvent{e})) != 1 {
		t.Fatal("event should appear during span")
	}
}
func TestCalendarTemplateParses(t *testing.T) {
	// registerCalendar's template uses an explicit, small FuncMap.
	// Keep the source file independent of the shared portal header.
	if !calendarHasUser([]int64{2, 3}, 3) || calendarHasUser([]int64{2, 3}, 4) {
		t.Fatal("wrong checked user logic")
	}
}

func TestCalendarTemplatesRender(t *testing.T) {
	t1, err := template.New("calendar.html").Funcs(template.FuncMap{"sharedSelected": calendarHasUser}).ParseFiles("templates/calendar.html", "templates/portal-nav.html")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	mine := calendarEvent{ID: 1, Title: "Личное дело", StartDate: "2026-11-06", EndDate: "2026-11-06", Color: "violet", IsMine: true, StartTime: "10:00", EndTime: "11:00", When: "6 ноября 2026"}
	shared := calendarEvent{ID: 2, Title: "Совместная встреча", StartDate: "2026-11-06", EndDate: "2026-11-06", Color: "blue", OwnerName: "Алексей", OwnerLogin: "alex", When: "6 ноября 2026"}
	samples := []calendarPage{
		{View: "month", Date: "2026-11-06", Filter: "all", PeriodLabel: "Ноябрь 2026", MonthRows: calendarGrid(date.AddDate(0, 0, -5), date, date, 1, []calendarEvent{mine, shared}), Weekdays: calendarWeekdayNames()},
		{View: "week", Date: "2026-11-06", Filter: "all", Days: calendarBuildDays(date, date, date, date, []calendarEvent{mine, shared}, date.Month())},
		{View: "day", Date: "2026-11-06", Filter: "all", Selected: &shared},
		{View: "day", Date: "2026-11-06", Filter: "all", Selected: &mine},
		{View: "day", Date: "2026-11-06", Filter: "all", ShowForm: true, FormMode: "new", Form: calendarForm{StartDate: "2026-11-06", EndDate: "2026-11-06", Color: "violet", Reminder: "none"}},
	}
	for _, p := range samples {
		var result bytes.Buffer
		if err := t1.Execute(&result, p); err != nil {
			t.Fatalf("%s form=%v: %v", p.View, p.ShowForm, err)
		}
		if !strings.Contains(result.String(), "Календарь") {
			t.Fatal("page missing")
		}
	}
	s, err := template.ParseFiles("templates/calendar-settings.html", "templates/portal-nav.html")
	if err != nil {
		t.Fatal(err)
	}
	var result bytes.Buffer
	err = s.Execute(&result, calendarSettingsPage{Settings: calendarSettings{Timezone: "Europe/Moscow", WeekStartsOn: 1}})
	if err != nil {
		t.Fatal(err)
	}
}
func calendarWeekdayNames() []string { return calendarWeekNames }
