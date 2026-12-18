// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/martinhammer/tickcli/tickbuddy"
)

// goalPeriodOut is a goal's period: N days, weeks or months.
type goalPeriodOut struct {
	Type  string `json:"type" jsonschema:"calendar (weeks and months as on the calendar, or 1 day), fixed (blocks of N days from the goal's start) or untilMet (each period ends on the day the goal is met and the next starts the day after; unit and count say when it is expected to be met)"`
	Unit  string `json:"unit,omitempty" jsonschema:"day, week or month"`
	Count int    `json:"count,omitempty" jsonschema:"How many days, weeks or months one period holds, 1 to 99"`
}

// goalOut is a goal version in a result (spec §6.1). Amounts are exact, as
// the API sends them.
type goalOut struct {
	Sentence   string        `json:"sentence,omitempty" jsonschema:"The goal as Tickbuddy writes it, such as At least 3 times per week. Left out when readOnly"`
	Comparison string        `json:"comparison" jsonschema:"atLeast, atMost, exactly or between"`
	Value      any           `json:"value" jsonschema:"The target: days on a yes/no or choice track, a count on a counter, an amount on a number track; between's lower end"`
	Value2     any           `json:"value2,omitempty" jsonschema:"between's upper end"`
	Aggregate  string        `json:"aggregate,omitempty" jsonschema:"A number goal's sum (in total) or average"`
	Period     goalPeriodOut `json:"period"`
	Options    []optionOut   `json:"options,omitempty" jsonschema:"A choice goal's options: the days with one of them count"`
	Unit       string        `json:"unit,omitempty" jsonschema:"A number track's unit"`
	Since      string        `json:"since" jsonschema:"The first day the goal applies"`
	Until      string        `json:"until,omitempty" jsonschema:"The first day it no longer applied; only on goals that ended"`
	ReadOnly   bool          `json:"readOnly,omitempty" jsonschema:"A goal from a newer Tickbuddy that TickLLMe can't read: its fields are as stored, it has no sentence, and it can't be changed until TickLLMe is updated"`
}

func newGoalOut(t tickbuddy.Track, v tickbuddy.GoalVersion) goalOut {
	out := goalOut{
		Comparison: v.Comparison, Value: v.Value,
		Period: goalPeriodOut{Type: v.Period.Type, Unit: v.Period.Unit, Count: v.Period.Count},
		Since:  v.Since.String(),
	}
	if t.GoalReadable(v) {
		out.Sentence = tickbuddy.GoalSentence(t, v)
	} else {
		out.ReadOnly = true
	}
	if v.Value2 != nil {
		out.Value2 = *v.Value2
	}
	if v.Aggregate != nil {
		out.Aggregate = *v.Aggregate
	}
	for _, n := range v.Options {
		o := optionOut{Value: n}
		if to, ok := t.Option(n); ok {
			o.Label = to.Label
		}
		out.Options = append(out.Options, o)
	}
	if t.IsNumber() {
		out.Unit = t.Unit
	}
	if v.Until != nil {
		out.Until = v.Until.String()
	}
	return out
}

// goalRunOut is a goal streak or break.
type goalRunOut struct {
	IsStreak bool   `json:"isStreak" jsonschema:"true for a goal streak (periods met in a row), false for a goal break"`
	Length   int    `json:"length" jsonschema:"In periods: multiply by period.count for days, weeks or months, except on an untilMet goal, whose periods have no fixed length"`
	From     string `json:"from"`
	To       string `json:"to"`
}

func newGoalRunOut(r *tickbuddy.Run) *goalRunOut {
	if r == nil {
		return nil
	}
	return &goalRunOut{IsStreak: r.IsStreak, Length: r.Length, From: r.From.String(), To: r.To.String()}
}

type spanOut struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// goalStandingOut is a track's current goal in get_stats: the goal and how
// it stands, as Tickbuddy works it out.
type goalStandingOut struct {
	goalOut
	Standing          string      `json:"standing,omitempty" jsonschema:"How the goal stands, in the app's words, such as 1 of 3 this week · Needed today · 3-week goal streak. Left out when readOnly"`
	OpenPeriod        *spanOut    `json:"openPeriod,omitempty" jsonschema:"The period running now: its first and last day; on an untilMet goal the last day is the expected one, in the past while overdue"`
	Progress          any         `json:"progress,omitempty" jsonschema:"So far in the open period: days, a count, or a number track's sum or average"`
	State             string      `json:"state,omitempty" jsonschema:"onTrack, neededToday (a tick is still needed today), met, cantBeMet, atLimit, overLimit, noEntries or inProgress; on an untilMet goal also overdue (past openPeriod.to and not met yet, so a tick is still needed) and reachedLate (met today, late: the period counts as missed)"`
	Remaining         any         `json:"remaining,omitempty" jsonschema:"Still needed in the open period"`
	DaysLeft          *int        `json:"daysLeft,omitempty" jsonschema:"Days left in the open period, today included; 0 while overdue"`
	NeededAtDayStart  bool        `json:"neededAtDayStart" jsonschema:"Whether a tick was needed today when the day began"`
	GoalStreak        *goalRunOut `json:"goalStreak,omitempty" jsonschema:"The goal streak or goal break running now"`
	LongestGoalStreak *goalRunOut `json:"longestGoalStreak,omitempty"`
	PeriodsMet        int         `json:"periodsMet" jsonschema:"Finished periods met, over every version with the current period"`
	PeriodsEvaluated  int         `json:"periodsEvaluated" jsonschema:"Finished periods evaluated, as periodsMet"`
}

// earlierGoalOut is a version that isn't the current one, with its result.
type earlierGoalOut struct {
	goalOut
	PeriodsMet       int `json:"periodsMet"`
	PeriodsEvaluated int `json:"periodsEvaluated"`
}

// standingText is GoalLine's progress, state and goal streak, joined.
func standingText(p tickbuddy.GoalLineParts) string {
	var parts []string
	for _, s := range []string{p.Progress, p.State, p.Streak} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// newGoalStanding is t's current goal v standing as gs (ok false: no entry
// for it in the stats, so the goal alone).
func newGoalStanding(t tickbuddy.Track, v tickbuddy.GoalVersion, gs tickbuddy.GoalStats, ok bool, today tickbuddy.Date) *goalStandingOut {
	out := &goalStandingOut{goalOut: newGoalOut(t, v)}
	if !ok {
		return out
	}
	if !out.ReadOnly {
		out.Standing = standingText(tickbuddy.GoalLine(t, v, gs, today))
	}
	if gs.Period != nil {
		out.OpenPeriod = &spanOut{gs.Period.From.String(), gs.Period.To.String()}
	}
	if gs.Progress != nil {
		out.Progress = *gs.Progress
	}
	if gs.State != nil {
		out.State = *gs.State
	}
	if gs.Remaining != nil {
		out.Remaining = *gs.Remaining
	}
	out.DaysLeft, out.NeededAtDayStart = gs.DaysLeft, gs.NeededAtDayStart
	out.GoalStreak, out.LongestGoalStreak = newGoalRunOut(gs.Current), newGoalRunOut(gs.LongestStreak)
	out.PeriodsMet, out.PeriodsEvaluated = gs.PeriodsMet, gs.PeriodsEvaluated
	return out
}

// goalEntry is a stats entry's goal entry for a goal, by its id.
func goalEntry(st tickbuddy.Stats, goalID int) (tickbuddy.GoalStats, bool) {
	for _, g := range st.Goals {
		if g.GoalID == goalID {
			return g, true
		}
	}
	return tickbuddy.GoalStats{}, false
}

// trackGoal is the track's goal among goals, if it has one.
func trackGoal(goals []tickbuddy.Goal, trackID int) (tickbuddy.Goal, bool) {
	for _, g := range goals {
		if g.TrackID == trackID {
			return g, true
		}
	}
	return tickbuddy.Goal{}, false
}

// earlierGoals are every version of g but the current one, oldest first,
// each with its own result from st.
func earlierGoals(t tickbuddy.Track, g tickbuddy.Goal, st tickbuddy.Stats) []earlierGoalOut {
	gs, _ := goalEntry(st, g.ID)
	versions := slices.Clone(g.Versions)
	slices.SortStableFunc(versions, func(a, b tickbuddy.GoalVersion) int { return a.Since.Compare(b.Since) })
	out := []earlierGoalOut{}
	for _, v := range versions {
		if t.Goal != nil && v.ID == t.Goal.ID {
			continue
		}
		c := gs.VersionCounts(v.ID)
		out = append(out, earlierGoalOut{goalOut: newGoalOut(t, v), PeriodsMet: c.PeriodsMet, PeriodsEvaluated: c.PeriodsEvaluated})
	}
	return out
}

// --- set_goal and end_goal ---

var (
	goalComparisons = []any{tickbuddy.GoalAtLeast, tickbuddy.GoalAtMost, tickbuddy.GoalExactly, tickbuddy.GoalBetween}
	goalAggregates  = []any{tickbuddy.GoalSum, tickbuddy.GoalAverage}
	goalUnits       = []any{tickbuddy.PeriodDay, tickbuddy.PeriodWeek, tickbuddy.PeriodMonth}
)

type setGoalIn struct {
	Track      string `json:"track" jsonschema:"The track's exact name (case doesn't matter) or #id"`
	Comparison string `json:"comparison" jsonschema:"atLeast, atMost, exactly or between"`
	Value      any    `json:"value" jsonschema:"The target. Yes/no and choice: how many days, a whole number. Counter: a whole number. Number track: an amount with a point, such as 20 or 10.4 (or \"10.4\"). With between, the lower end"`
	Value2     any    `json:"value2,omitempty" jsonschema:"between only: the upper end, in the same form as value"`
	Aggregate  string `json:"aggregate,omitempty" jsonschema:"Number tracks: sum (in total over the period) or average (of the days with an entry). On a 1-day period average when left out; sum there needs a Tickbuddy that has until_met. With until_met only sum, or leave out"`
	Every      *int   `json:"every,omitempty" jsonschema:"How many days, weeks or months one period holds, 1 to 99. Default 1 (every 2 weeks: every 2, period week)"`
	Period     string `json:"period" jsonschema:"day, week or month"`
	UntilMet   bool   `json:"until_met,omitempty" jsonschema:"The next period starts when the goal is met: the day after it's met, and a late goal shows as overdue until then. Only with atLeast or exactly; on a number track always in total. Default false, also when the goal being changed has it"`
	Options    []any  `json:"options,omitempty" jsonschema:"Choice tracks only: the options whose days count, each its label, \"#N\" for the option in place N, or N as a number"`
	Since      string `json:"since,omitempty" jsonschema:"Only for a track without a current goal: the first day, YYYY-MM-DD, today, yesterday or -N. Default today. A change to an existing goal always starts today"`
}

type endGoalIn struct {
	Track string `json:"track" jsonschema:"The track's exact name (case doesn't matter) or #id"`
}

type goalWriteOut struct {
	Today   string  `json:"today" jsonschema:"Today's date on the person's computer, YYYY-MM-DD"`
	Track   string  `json:"track"`
	TrackID int     `json:"trackId"`
	Action  string  `json:"action" jsonschema:"set_goal: created, changed (a new goal from today; earlier periods keep their results), fixed (changed in place, before its first period finished) or unchanged. end_goal: ended (from today) or removed (it started today)"`
	Goal    goalOut `json:"goal"`
}

// setGoalSchema is set_goal's input schema: as inferred, with the enums
// and the JSON kinds value, value2 and options take.
func setGoalSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[setGoalIn](nil)
	if err != nil {
		panic(err)
	}
	p := schema.Properties
	p["comparison"].Enum = goalComparisons
	p["aggregate"].Enum = goalAggregates
	p["period"].Enum = goalUnits
	p["value"].Types = []string{"number", "string"}
	p["value2"].Types = []string{"number", "string"}
	p["options"].Items = &jsonschema.Schema{Types: []string{"string", "integer"}}
	p["every"].Minimum, p["every"].Maximum = ptr(1.0), ptr(float64(tickbuddy.MaxGoalPeriodCount))
	return schema
}

func (s *srv) addGoalTools(m *mcp.Server) {
	setGoal := writeTool("set_goal", "Set a goal",
		"Sets a track's goal, or changes it from today: one sentence measured over a period, such as at least 3 times per week (comparison atLeast, value 3, period week) or at least 20 km in total per week (aggregate sum). With until_met the next period starts when the goal is met: at least 1 time within 10 days of the last time (value 1, every 10, period day). Say the goal's sentence and wait for a yes first. Each call can make a new version, so don't repeat it.", false)
	setGoal.InputSchema = setGoalSchema()
	mcp.AddTool(m, setGoal, s.setGoal)
	mcp.AddTool(m, writeTool("end_goal", "End a goal",
		"Ends a track's current goal from today; finished periods keep their results. A goal that started today is removed. Say which goal ends and wait for a yes first.", false),
		s.endGoal)
}

// goalTarget finds the track a goal write goes to: a track of a type
// TickLLMe knows, not archived, on a server with goals.
func (s *srv) goalTarget(ctx context.Context, query string) (tickbuddy.Track, error) {
	t, err := s.resolve(ctx, query)
	if err != nil {
		return t, err
	}
	if !t.Known() {
		return t, tickbuddy.NeedsNewerClient(t)
	}
	if t.IsArchived() {
		return t, archivedError(t)
	}
	if !s.Client.Has(tickbuddy.FeatureGoals) {
		return t, tickbuddy.NeedsNewerServer(tickbuddy.FeatureGoals)
	}
	return t, nil
}

func unreadableGoal(t tickbuddy.Track) error {
	return fmt.Errorf("%q has a goal TickLLMe can't read; TickLLMe update required", t.Name)
}

// goalAmount reads value or value2: on a Number track an amount in the
// API's form (a JSON number or a string, kept exact), on the others a
// whole number.
func goalAmount(t tickbuddy.Track, raw json.RawMessage) (string, error) {
	text := string(bytes.TrimSpace(raw))
	var str string
	if json.Unmarshal(raw, &str) == nil {
		text = strings.TrimSpace(str)
	}
	if t.IsNumber() {
		if !tickbuddy.ValidNumber(text) {
			return "", fmt.Errorf("%q goals take a number with a point, such as 20 or 10.4", t.Name)
		}
		return text, nil
	}
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return "", fmt.Errorf("%q goals take a whole number, such as 3", t.Name)
	}
	return text, nil
}

// goalFields reads set_goal's input for t.
func (s *srv) goalFields(t tickbuddy.Track, req *mcp.CallToolRequest, in setGoalIn) (tickbuddy.GoalFields, error) {
	f := tickbuddy.GoalFields{Comparison: in.Comparison, Aggregate: in.Aggregate}
	if !slices.Contains(goalComparisons, any(in.Comparison)) {
		return f, fmt.Errorf("comparison must be atLeast, atMost, exactly or between, not %q", in.Comparison)
	}
	if !slices.Contains(goalUnits, any(in.Period)) {
		return f, fmt.Errorf("period must be day, week or month, not %q", in.Period)
	}
	every := 1
	if in.Every != nil {
		every = *in.Every
	}
	if every < 1 || every > tickbuddy.MaxGoalPeriodCount {
		return f, fmt.Errorf("every must be 1 to %d, not %d", tickbuddy.MaxGoalPeriodCount, every)
	}
	f.Period = tickbuddy.GoalPeriod{Unit: in.Period, Count: every}
	if in.UntilMet {
		switch {
		case !s.Client.Has(tickbuddy.FeatureGoalsUntilMet):
			return f, tickbuddy.NeedsNewerServer(tickbuddy.FeatureGoalsUntilMet)
		case in.Comparison != tickbuddy.GoalAtLeast && in.Comparison != tickbuddy.GoalExactly:
			return f, fmt.Errorf("%q goals whose next period starts when they're met take atLeast or exactly", t.Name)
		case in.Aggregate == tickbuddy.GoalAverage:
			return f, errors.New("goals whose next period starts when they're met are always in total")
		case in.Aggregate == "" && t.IsNumber():
			f.Aggregate = tickbuddy.GoalSum
		}
		f.Period.Type = tickbuddy.PeriodUntilMet
	}

	raw, sent := rawArgument(req, "value")
	if !sent || isNull(raw) {
		return f, errors.New("value is missing: the goal's target")
	}
	var err error
	if f.Value, err = goalAmount(t, raw); err != nil {
		return f, err
	}
	if raw, sent := rawArgument(req, "value2"); sent && !isNull(raw) {
		if f.Value2, err = goalAmount(t, raw); err != nil {
			return f, err
		}
	}
	if raw, sent := rawArgument(req, "options"); sent && !isNull(raw) {
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return f, errors.New("options must be a list of option labels, \"#N\" or places")
		}
		if !t.IsChoice() {
			return f, fmt.Errorf("%q is a %s track; only choice goals have options", t.Name, typeName(t))
		}
		f.Options = []int{}
		for _, item := range items {
			place, err := choiceValue(t, item)
			if err != nil {
				return f, err
			}
			if !slices.Contains(f.Options, place) {
				f.Options = append(f.Options, place)
			}
		}
		slices.Sort(f.Options)
	}
	return f, nil
}

// periodOf is the period f's write gives: a week or month on the calendar,
// N days fixed (1 day alike either way), or any of them until it's met.
func periodOf(f tickbuddy.GoalFields) tickbuddy.GoalPeriod {
	p := f.Period
	if p.Type == tickbuddy.PeriodUntilMet {
		return p
	}
	p.Type = tickbuddy.PeriodCalendar
	if p.Unit == tickbuddy.PeriodDay && p.Count > 1 {
		p.Type = tickbuddy.PeriodFixed
	}
	return p
}

// sameGoal reports whether f asks for exactly version v.
func sameGoal(v tickbuddy.GoalVersion, f tickbuddy.GoalFields) bool {
	same := func(d *tickbuddy.Decimal, s string) bool {
		if s == "" {
			return d == nil
		}
		x, err := tickbuddy.ParseDecimal(s)
		return err == nil && d != nil && x == *d
	}
	aggregate := ""
	if v.Aggregate != nil {
		aggregate = *v.Aggregate
	}
	options := slices.Clone(v.Options)
	slices.Sort(options)
	return v.Comparison == f.Comparison && same(&v.Value, f.Value) && same(v.Value2, f.Value2) &&
		aggregate == f.Aggregate && slices.Equal(options, f.Options) && tickbuddy.SamePeriod(v.Period, periodOf(f))
}

// newest is the goal's version without an end: the one a write just made
// current (or that starts later).
func newest(g tickbuddy.Goal) (tickbuddy.GoalVersion, bool) {
	for i := len(g.Versions) - 1; i >= 0; i-- {
		if g.Versions[i].Until == nil {
			return g.Versions[i], true
		}
	}
	return tickbuddy.GoalVersion{}, false
}

func (s *srv) setGoal(ctx context.Context, req *mcp.CallToolRequest, in setGoalIn) (*mcp.CallToolResult, goalWriteOut, error) {
	today := s.today()
	out := goalWriteOut{Today: today.String()}
	if err := s.connect(ctx); err != nil {
		return nil, out, s.fail(err)
	}
	t, err := s.goalTarget(ctx, in.Track)
	if err != nil {
		return nil, out, s.fail(err)
	}
	out.Track, out.TrackID = t.Name, t.ID
	f, err := s.goalFields(t, req, in)
	if err != nil {
		return nil, out, s.fail(err)
	}
	var since tickbuddy.Date
	if strings.TrimSpace(in.Since) != "" {
		if since, err = tickbuddy.ParseDate(in.Since, today); err != nil {
			return nil, out, s.fail(err)
		}
	}
	goals, err := s.Client.Goals(ctx, t.ID)
	if err != nil {
		return nil, out, s.fail(err)
	}
	g, has := trackGoal(goals, t.ID)
	cur, hasCurrent := g.Current(today)

	var written tickbuddy.Goal
	switch {
	case !has:
		if since.IsZero() {
			since = today
		}
		written, err = s.Client.CreateGoal(ctx, t.ID, f, since)
		out.Action = "created"
	case !hasCurrent:
		if since.IsZero() {
			since = today
		}
		written, err = s.Client.AddGoalVersion(ctx, g.ID, f, since)
		out.Action = "created"
	case !t.GoalReadable(cur):
		return nil, out, s.fail(unreadableGoal(t))
	case !since.IsZero() && since != today:
		return nil, out, s.fail(fmt.Errorf("%q already has a goal, so a change starts today; leave since out", t.Name))
	case sameGoal(cur, f):
		out.Action, out.Goal = "unchanged", newGoalOut(t, cur)
		return nil, out, nil
	default:
		var stats []tickbuddy.Stats
		if stats, err = s.Client.Stats(ctx, today, t.ID, false, false); err != nil {
			return nil, out, s.fail(err)
		}
		firstOpen := !cur.Since.Before(today)
		if len(stats) > 0 {
			if gs, ok := stats[0].GoalStats(g.ID, cur.ID); ok && gs.Period != nil && !cur.Since.Before(gs.Period.From) {
				firstOpen = true
			}
		}
		if firstOpen {
			written, err = s.Client.FixGoalVersion(ctx, g.ID, cur.ID, f)
			out.Action = "fixed"
		} else {
			written, err = s.Client.AddGoalVersion(ctx, g.ID, f, today)
			out.Action = "changed"
		}
	}
	if err != nil {
		return nil, out, s.fail(readOnly(t, err))
	}
	v, ok := newest(written)
	if !ok {
		return nil, out, s.fail(errors.New("tickbuddy answered without the new goal"))
	}
	out.Goal = newGoalOut(t, v)
	return nil, out, nil
}

func (s *srv) endGoal(ctx context.Context, _ *mcp.CallToolRequest, in endGoalIn) (*mcp.CallToolResult, goalWriteOut, error) {
	today := s.today()
	out := goalWriteOut{Today: today.String()}
	if err := s.connect(ctx); err != nil {
		return nil, out, s.fail(err)
	}
	t, err := s.goalTarget(ctx, in.Track)
	if err != nil {
		return nil, out, s.fail(err)
	}
	out.Track, out.TrackID = t.Name, t.ID
	goals, err := s.Client.Goals(ctx, t.ID)
	if err != nil {
		return nil, out, s.fail(err)
	}
	g, _ := trackGoal(goals, t.ID)
	cur, ok := g.Current(today)
	switch {
	case !ok:
		return nil, out, s.fail(fmt.Errorf("%q has no goal to end", t.Name))
	case !t.GoalReadable(cur):
		return nil, out, s.fail(unreadableGoal(t))
	case cur.Since == today:
		// The server refuses an end on the first day; nothing was
		// evaluated yet, so the version goes, as the web's End goal does.
		if err := s.Client.DeleteGoalVersion(ctx, g.ID, cur.ID); err != nil {
			return nil, out, s.fail(readOnly(t, err))
		}
		out.Action, out.Goal = "removed", newGoalOut(t, cur)
		return nil, out, nil
	}
	written, err := s.Client.EndGoalVersion(ctx, g.ID, cur.ID, today)
	if err != nil {
		return nil, out, s.fail(readOnly(t, err))
	}
	ended, ok := written.Version(cur.ID)
	if !ok {
		ended = cur
		ended.Until = &today
	}
	out.Action, out.Goal = "ended", newGoalOut(t, ended)
	return nil, out, nil
}
