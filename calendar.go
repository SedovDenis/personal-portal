package main

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Calendar is a separate Personal Portal module. All DB reads and writes are
// scoped to the current portal user; recipients have read-only access.
type calendarApp struct {
	db               *pgxpool.Pool
	auth             *portalAuth
	pageTemplate     *template.Template
	settingsTemplate *template.Template
}

type calendarSettings struct {
	Timezone       string
	WeekStartsOn   int
	NotifyTelegram bool
	NotifyBrowser  bool
	NotifyPortal   bool
}

type calendarUser struct {
	ID                    int64
	Username, DisplayName string
}

type calendarEvent struct {
	ID, OwnerID                                                int64
	Title, Description, StartDate, EndDate, StartTime, EndTime string
	Color, Timezone, OwnerName, OwnerLogin                     string
	AllDay, IsMine                                             bool
	ReminderMinutes                                            *int
	When, TimeLabel                                            string
}

type calendarForm struct {
	ID                                                                int64
	Title, Description, StartDate, EndDate, StartTime, EndTime, Color string
	AllDay                                                            bool
	Reminder                                                          string
	SharedWith                                                        []int64
}

type calendarDay struct {
	Date, Number, Weekday               string
	IsCurrentMonth, IsToday, IsSelected bool
	Events                              []calendarEvent
	PreviewEvents                       []calendarEvent
	Overflow                            int
}

type calendarPage struct {
	Nav                                                                portalNav
	CSRFToken                                                          string
	View, Filter, Date, PeriodLabel, PreviousDate, NextDate, TodayDate string
	Weekdays                                                           []string
	MonthRows                                                          [][]calendarDay
	Days                                                               []calendarDay
	Events                                                             []calendarEvent
	Upcoming                                                           []calendarEvent
	Selected                                                           *calendarEvent
	Form                                                               calendarForm
	FormMode, Error                                                    string
	Collaborators                                                      []calendarUser
	ShowForm                                                           bool
	TotalCount, MineCount, SharedCount                                 int
}

type calendarSettingsPage struct {
	Nav      portalNav
	Token    string
	Settings calendarSettings
	Saved    bool
}

var calendarTZOptions = map[string]bool{
	"Europe/Moscow": true, "Europe/Berlin": true, "Europe/Kaliningrad": true,
	"Asia/Yekaterinburg": true, "Asia/Novosibirsk": true, "Asia/Vladivostok": true,
	"UTC": true,
}

var calendarColors = map[string]bool{
	"violet": true, "blue": true, "green": true, "amber": true, "rose": true,
}

var calendarMonths = []string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}
var calendarMonthsTitle = []string{"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь", "Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь"}
var calendarWeekNames = []string{"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"}

func registerCalendar(db *pgxpool.Pool, auth *portalAuth) {
	t, err := template.New("calendar.html").Funcs(template.FuncMap{"sharedSelected": calendarHasUser}).ParseFiles("templates/calendar.html", "templates/portal-nav.html")
	if err != nil {
		log.Fatalf("calendar template: %v", err)
	}
	s, err := template.ParseFiles("templates/calendar-settings.html", "templates/portal-nav.html")
	if err != nil {
		log.Fatalf("calendar settings template: %v", err)
	}
	app := &calendarApp{db: db, auth: auth, pageTemplate: t, settingsTemplate: s}
	http.HandleFunc("GET /calendar", app.index)
	http.HandleFunc("POST /calendar/events", app.createEvent)
	http.HandleFunc("POST /calendar/events/update", app.updateEvent)
	http.HandleFunc("POST /calendar/events/delete", app.deleteEvent)
	http.HandleFunc("GET /calendar/settings", app.settingsPage)
	http.HandleFunc("POST /calendar/settings", app.saveSettings)
}

func (a *calendarApp) currentUser(r *http.Request) *portalUser { return a.auth.userFromRequest(r) }

func (a *calendarApp) verify(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректные данные формы", http.StatusBadRequest)
		return false
	}
	if !a.auth.verifyCSRF(r, r.PostForm.Get("csrf_token")) {
		http.Error(w, "Сессия или защитный токен устарели. Обновите страницу.", http.StatusForbidden)
		return false
	}
	return true
}

func (a *calendarApp) getSettings(ctx context.Context, userID int64) (calendarSettings, error) {
	v := calendarSettings{Timezone: "Europe/Moscow", WeekStartsOn: 1, NotifyPortal: true}
	err := a.db.QueryRow(ctx, `SELECT timezone,week_starts_on,notify_telegram,notify_browser,notify_portal
        FROM calendar_preferences WHERE user_id=$1`, userID).Scan(&v.Timezone, &v.WeekStartsOn, &v.NotifyTelegram, &v.NotifyBrowser, &v.NotifyPortal)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil
	}
	return v, err
}

func calendarLocation(name string) *time.Location {
	if !calendarTZOptions[name] {
		name = "Europe/Moscow"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

func calendarParseDate(raw string, fallback time.Time) time.Time {
	t, err := time.Parse("2006-01-02", raw)
	if err != nil || t.Year() < 2000 || t.Year() > 2100 {
		return dateOnly(fallback)
	}
	return t
}
func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
func calendarISO(t time.Time) string { return t.Format("2006-01-02") }
func calendarNextDate(date time.Time, view string, delta int) time.Time {
	switch view {
	case "day":
		return date.AddDate(0, 0, delta)
	case "week":
		return date.AddDate(0, 0, 7*delta)
	default:
		return date.AddDate(0, delta, 0)
	}
}
func calendarWeekStart(t time.Time, weekStartsOn int) time.Time {
	weekday := int(t.Weekday())
	offset := weekday
	if weekStartsOn == 1 {
		offset = (weekday + 6) % 7
	}
	return dateOnly(t).AddDate(0, 0, -offset)
}
func calendarPeriod(date time.Time, view string, weekStarts int) (time.Time, time.Time, string) {
	switch view {
	case "day":
		return dateOnly(date), dateOnly(date), fmt.Sprintf("%d %s %d", date.Day(), calendarMonths[int(date.Month())-1], date.Year())
	case "week":
		first := calendarWeekStart(date, weekStarts)
		last := first.AddDate(0, 0, 6)
		label := fmt.Sprintf("%d %s — %d %s %d", first.Day(), calendarMonths[int(first.Month())-1], last.Day(), calendarMonths[int(last.Month())-1], last.Year())
		return first, last, label
	default:
		first := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
		last := first.AddDate(0, 1, -1)
		return first, last, fmt.Sprintf("%s %d", calendarMonthsTitle[int(date.Month())-1], date.Year())
	}
}

func (a *calendarApp) listEvents(ctx context.Context, userID int64, first, last time.Time, filter string) ([]calendarEvent, error) {
	if filter != "mine" && filter != "shared" {
		filter = "all"
	}
	rows, err := a.db.Query(ctx, `
        SELECT e.id,e.owner_id,e.title,e.description,
          to_char(e.starts_on,'YYYY-MM-DD'),to_char(e.ends_on,'YYYY-MM-DD'),
          COALESCE(to_char(e.starts_at,'HH24:MI'),''),COALESCE(to_char(e.ends_at,'HH24:MI'),''),
          e.is_all_day,e.color,e.timezone,COALESCE(e.reminder_minutes,-1),
          u.display_name,u.username,(e.owner_id=$1) AS is_mine
        FROM calendar_events e JOIN portal_users u ON u.id=e.owner_id
        WHERE e.starts_on <= $3::date AND e.ends_on >= $2::date
          AND (e.owner_id=$1 OR EXISTS(SELECT 1 FROM calendar_event_shares s WHERE s.event_id=e.id AND s.user_id=$1))
          AND ($4='all' OR ($4='mine' AND e.owner_id=$1) OR ($4='shared' AND e.owner_id<>$1))
        ORDER BY e.starts_on,e.starts_at NULLS FIRST,e.id`, userID, calendarISO(first), calendarISO(last), filter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]calendarEvent, 0)
	for rows.Next() {
		var e calendarEvent
		var reminder int
		if err := rows.Scan(&e.ID, &e.OwnerID, &e.Title, &e.Description, &e.StartDate, &e.EndDate, &e.StartTime, &e.EndTime, &e.AllDay, &e.Color, &e.Timezone, &reminder, &e.OwnerName, &e.OwnerLogin, &e.IsMine); err != nil {
			return nil, err
		}
		if reminder >= 0 {
			e.ReminderMinutes = &reminder
		}
		e.TimeLabel = calendarTimeLabel(e)
		e.When = calendarWhen(e)
		events = append(events, e)
	}
	return events, rows.Err()
}

func calendarTimeLabel(e calendarEvent) string {
	if e.AllDay {
		return "Весь день"
	}
	if e.StartDate == e.EndDate {
		return e.StartTime + "–" + e.EndTime
	}
	return e.StartTime + " · до " + e.EndDate
}
func calendarWhen(e calendarEvent) string {
	start, err := time.Parse("2006-01-02", e.StartDate)
	if err != nil {
		return ""
	}
	label := fmt.Sprintf("%d %s %d", start.Day(), calendarMonths[int(start.Month())-1], start.Year())
	if e.StartDate != e.EndDate {
		end, err := time.Parse("2006-01-02", e.EndDate)
		if err == nil {
			label += fmt.Sprintf(" — %d %s %d", end.Day(), calendarMonths[int(end.Month())-1], end.Year())
		}
	}
	if e.AllDay {
		return label + " · весь день"
	}
	if e.StartDate == e.EndDate {
		return label + " · " + e.StartTime + "–" + e.EndTime
	}
	return label + " · " + e.StartTime + " — " + e.EndTime
}
func calendarDayEvents(day time.Time, events []calendarEvent) []calendarEvent {
	key := calendarISO(day)
	filtered := make([]calendarEvent, 0)
	for _, e := range events {
		if e.StartDate <= key && e.EndDate >= key {
			filtered = append(filtered, e)
		}
	}
	return filtered
}
func calendarBuildDays(first, last, selected, today time.Time, events []calendarEvent, month time.Month) []calendarDay {
	days := make([]calendarDay, 0)
	for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
		list := calendarDayEvents(day, events)
		preview := list
		overflow := 0
		if len(list) > 3 {
			preview = list[:3]
			overflow = len(list) - 3
		}
		days = append(days, calendarDay{
			PreviewEvents: preview, Overflow: overflow,
			Date: calendarISO(day), Number: strconv.Itoa(day.Day()), Weekday: calendarWeekNames[(int(day.Weekday())+6)%7],
			IsCurrentMonth: day.Month() == month, IsToday: day.Equal(today), IsSelected: day.Equal(selected), Events: list,
		})
	}
	return days
}
func calendarGrid(firstMonth, selected, today time.Time, weekStarts int, events []calendarEvent) [][]calendarDay {
	start := calendarWeekStart(firstMonth, weekStarts)
	last := firstMonth.AddDate(0, 1, -1)
	end := calendarWeekStart(last, weekStarts).AddDate(0, 0, 6)
	days := calendarBuildDays(start, end, selected, today, events, firstMonth.Month())
	rows := make([][]calendarDay, 0, 6)
	for i := 0; i < len(days); i += 7 {
		rows = append(rows, days[i:i+7])
	}
	return rows
}
func calendarWeekdayTitles(weekStarts int) []string {
	if weekStarts == 0 {
		return []string{"Вс", "Пн", "Вт", "Ср", "Чт", "Пт", "Сб"}
	}
	return append([]string(nil), calendarWeekNames...)
}
func calendarShiftMonthDate(date time.Time, delta int) time.Time {
	return time.Date(date.Year(), date.Month()+time.Month(delta), 1, 0, 0, 0, 0, time.UTC)
}
func calendarURL(view, date, filter string) string {
	values := url.Values{"view": {view}, "date": {date}}
	if filter != "all" && filter != "" {
		values.Set("filter", filter)
	}
	return "/calendar?" + values.Encode()
}

func (a *calendarApp) users(ctx context.Context, ownerID int64) ([]calendarUser, error) {
	rows, err := a.db.Query(ctx, `SELECT id,username,display_name FROM portal_users WHERE id<>$1 ORDER BY lower(display_name),id LIMIT 200`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make([]calendarUser, 0)
	for rows.Next() {
		var u calendarUser
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}
func (a *calendarApp) sharedWith(ctx context.Context, eventID, ownerID int64) ([]int64, error) {
	rows, err := a.db.Query(ctx, `SELECT s.user_id FROM calendar_event_shares s JOIN calendar_events e ON e.id=s.event_id WHERE s.event_id=$1 AND e.owner_id=$2 ORDER BY s.user_id`, eventID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func calendarHasUser(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func (a *calendarApp) index(w http.ResponseWriter, r *http.Request) {
	user := a.currentUser(r)
	if user == nil {
		http.Error(w, "Нужен вход в аккаунт", http.StatusUnauthorized)
		return
	}
	prefs, err := a.getSettings(r.Context(), user.ID)
	if err != nil {
		a.internalError(w, "calendar prefs", err)
		return
	}
	view := r.URL.Query().Get("view")
	if view != "week" && view != "day" {
		view = "month"
	}
	filter := r.URL.Query().Get("filter")
	if filter != "mine" && filter != "shared" {
		filter = "all"
	}
	today := dateOnly(time.Now().In(calendarLocation(prefs.Timezone)))
	date := calendarParseDate(r.URL.Query().Get("date"), today)
	first, last, label := calendarPeriod(date, view, prefs.WeekStartsOn)
	queryStart, queryEnd := first, last
	if view == "month" {
		queryStart = calendarWeekStart(first, prefs.WeekStartsOn)
		queryEnd = calendarWeekStart(last, prefs.WeekStartsOn).AddDate(0, 0, 6)
	}
	events, err := a.listEvents(r.Context(), user.ID, queryStart, queryEnd, filter)
	if err != nil {
		a.internalError(w, "calendar events", err)
		return
	}
	p := calendarPage{
		Nav: newPortalNav(user, a.auth.csrf(r), "calendar"), CSRFToken: a.auth.csrf(r),
		View: view, Filter: filter, Date: calendarISO(date), PeriodLabel: label, TodayDate: calendarISO(today),
		Weekdays: calendarWeekdayTitles(prefs.WeekStartsOn), Events: events,
	}
	prev := calendarNextDate(date, view, -1)
	next := calendarNextDate(date, view, 1)
	if view == "month" {
		prev = calendarShiftMonthDate(date, -1)
		next = calendarShiftMonthDate(date, 1)
	}
	p.PreviousDate = calendarISO(prev)
	p.NextDate = calendarISO(next)
	for _, e := range events {
		if e.IsMine {
			p.MineCount++
		} else {
			p.SharedCount++
		}
	}
	p.TotalCount = len(events)
	if view == "month" {
		p.MonthRows = calendarGrid(first, date, today, prefs.WeekStartsOn, events)
	} else {
		p.Days = calendarBuildDays(first, last, date, today, events, first.Month())
	}
	// Selection is explicit: never open the editor by default.
	if id, err := strconv.ParseInt(r.URL.Query().Get("event"), 10, 64); err == nil && id > 0 {
		for i := range events {
			if events[i].ID == id {
				p.Selected = &events[i]
				break
			}
		}
	}
	if id, err := strconv.ParseInt(r.URL.Query().Get("edit"), 10, 64); err == nil && id > 0 {
		for i := range events {
			if events[i].ID == id && events[i].IsMine {
				p.Selected = &events[i]
				p.ShowForm = true
				p.FormMode = "edit"
				p.Form = calendarForm{ID: events[i].ID, Title: events[i].Title, Description: events[i].Description,
					StartDate: events[i].StartDate, EndDate: events[i].EndDate, StartTime: events[i].StartTime,
					EndTime: events[i].EndTime, AllDay: events[i].AllDay, Color: events[i].Color,
					Reminder: calendarReminderText(events[i].ReminderMinutes)}
				p.Form.SharedWith, err = a.sharedWith(r.Context(), id, user.ID)
				if err != nil {
					a.internalError(w, "calendar shared list", err)
					return
				}
				break
			}
		}
	}
	if r.URL.Query().Get("mode") == "new" {
		p.Selected = nil
		p.ShowForm = true
		p.FormMode = "new"
		p.Form = calendarForm{StartDate: calendarISO(date), EndDate: calendarISO(date), StartTime: "09:00", EndTime: "10:00", Color: "violet", Reminder: "none"}
	}
	p.Collaborators, err = a.users(r.Context(), user.ID)
	if err != nil {
		a.internalError(w, "calendar users", err)
		return
	}
	for _, e := range events {
		key := e.StartDate
		if key >= calendarISO(today) && len(p.Upcoming) < 5 {
			p.Upcoming = append(p.Upcoming, e)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.pageTemplate.Execute(w, p); err != nil {
		log.Printf("calendar template: %v", err)
	}
}
func calendarReminderText(v *int) string {
	if v == nil {
		return "none"
	}
	return strconv.Itoa(*v)
}
func (a *calendarApp) internalError(w http.ResponseWriter, where string, err error) {
	log.Printf("%s: %v", where, err)
	http.Error(w, "Ошибка календаря", http.StatusInternalServerError)
}

func (a *calendarApp) settingsPage(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	if u == nil {
		http.Error(w, "Нужен вход", 401)
		return
	}
	prefs, err := a.getSettings(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, "calendar settings", err)
		return
	}
	p := calendarSettingsPage{Nav: newPortalNav(u, a.auth.csrf(r), "calendar"), Token: a.auth.csrf(r), Settings: prefs, Saved: r.URL.Query().Get("saved") == "1"}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.settingsTemplate.Execute(w, p); err != nil {
		log.Printf("calendar settings template: %v", err)
	}
}
func (a *calendarApp) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !a.verify(w, r) {
		return
	}
	u := a.currentUser(r)
	tz := r.PostForm.Get("timezone")
	if !calendarTZOptions[tz] {
		http.Error(w, "Неподдерживаемый часовой пояс", 400)
		return
	}
	weekday, err := strconv.Atoi(r.PostForm.Get("week_starts_on"))
	if err != nil || (weekday != 0 && weekday != 1) {
		http.Error(w, "Некорректный первый день недели", 400)
		return
	}
	_, err = a.db.Exec(r.Context(), `INSERT INTO calendar_preferences(user_id,timezone,week_starts_on,notify_telegram,notify_browser,notify_portal)
        VALUES($1,$2,$3,$4,$5,$6)
        ON CONFLICT(user_id) DO UPDATE SET timezone=EXCLUDED.timezone,week_starts_on=EXCLUDED.week_starts_on,
        notify_telegram=EXCLUDED.notify_telegram,notify_browser=EXCLUDED.notify_browser,notify_portal=EXCLUDED.notify_portal,updated_at=NOW()`,
		u.ID, tz, weekday, r.PostForm.Get("notify_telegram") == "on", r.PostForm.Get("notify_browser") == "on", r.PostForm.Get("notify_portal") == "on")
	if err != nil {
		a.internalError(w, "calendar settings update", err)
		return
	}
	http.Redirect(w, r, "/calendar/settings?saved=1", http.StatusSeeOther)
}

func parseCalendarForm(r *http.Request) (calendarForm, error) {
	f := calendarForm{
		Title: strings.TrimSpace(r.PostForm.Get("title")), Description: strings.TrimSpace(r.PostForm.Get("description")),
		StartDate: r.PostForm.Get("start_date"), EndDate: r.PostForm.Get("end_date"),
		StartTime: r.PostForm.Get("start_time"), EndTime: r.PostForm.Get("end_time"),
		Color: r.PostForm.Get("color"), AllDay: r.PostForm.Get("all_day") == "on",
		Reminder: r.PostForm.Get("reminder"),
	}
	if f.EndDate == "" {
		f.EndDate = f.StartDate
	}
	if !calendarColors[f.Color] {
		return f, errors.New("Выберите цвет из предложенных вариантов")
	}
	if f.Title == "" || utf8.RuneCountInString(f.Title) > 180 {
		return f, errors.New("Название события: от 1 до 180 символов")
	}
	if utf8.RuneCountInString(f.Description) > 10000 {
		return f, errors.New("Описание слишком длинное")
	}
	from, err1 := time.Parse("2006-01-02", f.StartDate)
	to, err2 := time.Parse("2006-01-02", f.EndDate)
	if err1 != nil || err2 != nil || from.Year() < 2000 || to.Year() > 2100 || to.Before(from) || to.Sub(from) > time.Hour*24*3660 {
		return f, errors.New("Проверьте даты события")
	}
	if f.AllDay {
		f.StartTime = ""
		f.EndTime = ""
	} else {
		st, e1 := time.Parse("15:04", f.StartTime)
		et, e2 := time.Parse("15:04", f.EndTime)
		if e1 != nil || e2 != nil || (from.Equal(to) && !et.After(st)) {
			return f, errors.New("Укажите корректное время начала и окончания")
		}
	}
	validReminders := map[string]bool{"none": true, "0": true, "5": true, "15": true, "60": true, "1440": true}
	if !validReminders[f.Reminder] {
		return f, errors.New("Некорректное время напоминания")
	}
	if len(r.PostForm["share_user_id"]) > 100 {
		return f, errors.New("Слишком много участников")
	}
	used := make(map[int64]bool)
	for _, str := range r.PostForm["share_user_id"] {
		id, err := strconv.ParseInt(str, 10, 64)
		if err != nil || id <= 0 {
			return f, errors.New("Некорректный участник")
		}
		if !used[id] {
			used[id] = true
			f.SharedWith = append(f.SharedWith, id)
		}
	}
	sort.Slice(f.SharedWith, func(i, j int) bool { return f.SharedWith[i] < f.SharedWith[j] })
	return f, nil
}
func calendarReminderArg(s string) any {
	if s == "none" {
		return nil
	}
	i, _ := strconv.Atoi(s)
	return i
}
func calendarTimeArg(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (a *calendarApp) writeShares(ctx context.Context, tx pgx.Tx, eventID, ownerID int64, ids []int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM calendar_event_shares WHERE event_id=$1`, eventID); err != nil {
		return err
	}
	for _, id := range ids {
		if id == ownerID {
			return errors.New("Нельзя поделиться с самим собой")
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_users WHERE id=$1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errors.New("Указан несуществующий пользователь")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO calendar_event_shares(event_id,user_id) VALUES($1,$2)`, eventID, id); err != nil {
			return err
		}
	}
	return nil
}
func (a *calendarApp) saveEvent(w http.ResponseWriter, r *http.Request, update bool) {
	if !a.verify(w, r) {
		return
	}
	u := a.currentUser(r)
	f, err := parseCalendarForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	prefs, err := a.getSettings(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, "calendar prefs", err)
		return
	}
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		a.internalError(w, "calendar tx", err)
		return
	}
	defer tx.Rollback(r.Context())
	var id int64
	if update {
		id, err = strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Некорректное событие", 400)
			return
		}
		err = tx.QueryRow(r.Context(), `UPDATE calendar_events SET title=$1,description=$2,starts_on=$3::date,ends_on=$4::date,
                starts_at=$5::time,ends_at=$6::time,is_all_day=$7,color=$8,reminder_minutes=$9,updated_at=NOW()
            WHERE id=$10 AND owner_id=$11 RETURNING id`, f.Title, f.Description, f.StartDate, f.EndDate,
			calendarTimeArg(f.StartTime), calendarTimeArg(f.EndTime), f.AllDay, f.Color, calendarReminderArg(f.Reminder), id, u.ID).Scan(&id)
	} else {
		err = tx.QueryRow(r.Context(), `INSERT INTO calendar_events(owner_id,title,description,starts_on,ends_on,starts_at,ends_at,is_all_day,color,reminder_minutes,timezone)
            VALUES($1,$2,$3,$4::date,$5::date,$6::time,$7::time,$8,$9,$10,$11) RETURNING id`, u.ID, f.Title, f.Description, f.StartDate, f.EndDate,
			calendarTimeArg(f.StartTime), calendarTimeArg(f.EndTime), f.AllDay, f.Color, calendarReminderArg(f.Reminder), prefs.Timezone).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Изменять событие может только владелец", http.StatusForbidden)
		return
	}
	if err != nil {
		a.internalError(w, "calendar save event", err)
		return
	}
	if err := a.writeShares(r.Context(), tx, id, u.ID, f.SharedWith); err != nil {
		if strings.Contains(err.Error(), "пользователь") || strings.Contains(err.Error(), "самим") {
			http.Error(w, err.Error(), 400)
		} else {
			a.internalError(w, "calendar shares", err)
		}
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		a.internalError(w, "calendar commit", err)
		return
	}
	values := url.Values{"view": {"month"}, "date": {f.StartDate}, "event": {strconv.FormatInt(id, 10)}}
	http.Redirect(w, r, "/calendar?"+values.Encode(), http.StatusSeeOther)
}
func (a *calendarApp) createEvent(w http.ResponseWriter, r *http.Request) { a.saveEvent(w, r, false) }
func (a *calendarApp) updateEvent(w http.ResponseWriter, r *http.Request) { a.saveEvent(w, r, true) }
func (a *calendarApp) deleteEvent(w http.ResponseWriter, r *http.Request) {
	if !a.verify(w, r) {
		return
	}
	if r.PostForm.Get("confirm") != "delete" {
		http.Error(w, "Требуется подтверждение удаления", 400)
		return
	}
	id, err := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Некорректный ID события", 400)
		return
	}
	result, err := a.db.Exec(r.Context(), `DELETE FROM calendar_events WHERE id=$1 AND owner_id=$2`, id, a.currentUser(r).ID)
	if err != nil {
		a.internalError(w, "calendar delete", err)
		return
	}
	if result.RowsAffected() == 0 {
		http.Error(w, "Удалять событие может только владелец", http.StatusForbidden)
		return
	}
	http.Redirect(w, r, "/calendar", http.StatusSeeOther)
}
