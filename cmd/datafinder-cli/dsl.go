package main

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	shanghaiTimezone = "Asia/Shanghai"
	dateLayout       = "2006-01-02"
	minWindowDays    = 1
	maxWindowDays    = 31
)

// shanghaiZone is a fixed UTC+8 zone. China has no daylight saving time, so a
// fixed zone gives the same Asia/Shanghai calendar boundaries without relying
// on host tzdata being installed.
var shanghaiZone = time.FixedZone(shanghaiTimezone, 8*60*60)

var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// identifierPattern keeps event and property identifiers to the snake_case
// style DataFinder uses, and prevents control characters or empty values from
// entering the DSL.
var identifierPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

type dateWindow struct {
	start time.Time
	end   time.Time
}

// parseDateWindow validates an inclusive [start, end] window of calendar days
// in Asia/Shanghai. The window must cover 1..31 natural days.
func parseDateWindow(startRaw, endRaw string) (dateWindow, error) {
	if !datePattern.MatchString(startRaw) || !datePattern.MatchString(endRaw) {
		return dateWindow{}, newCLIError(errCodeInvalidDate, "--start and --end must use YYYY-MM-DD")
	}
	startDay, err := time.ParseInLocation(dateLayout, startRaw, shanghaiZone)
	if err != nil {
		return dateWindow{}, newCLIError(errCodeInvalidDate, "invalid --start date %q", startRaw)
	}
	endDay, err := time.ParseInLocation(dateLayout, endRaw, shanghaiZone)
	if err != nil {
		return dateWindow{}, newCLIError(errCodeInvalidDate, "invalid --end date %q", endRaw)
	}
	if endDay.Before(startDay) {
		return dateWindow{}, newCLIError(errCodeInvalidDate, "--end must not be before --start")
	}
	days := int(endDay.Sub(startDay).Hours()/24) + 1
	if days < minWindowDays || days > maxWindowDays {
		return dateWindow{}, newCLIError(errCodeInvalidDate, "date window must cover %d..%d days, got %d", minWindowDays, maxWindowDays, days)
	}
	return dateWindow{
		start: startDay,
		end:   endDay.Add(23*time.Hour + 59*time.Minute + 59*time.Second),
	}, nil
}

func (w dateWindow) unixRange() [2]int64 {
	return [2]int64{w.start.Unix(), w.end.Unix()}
}

type dslResource struct {
	ProjectIDs []json.Number `json:"project_ids"`
	SubjectIDs []int         `json:"subject_ids"`
	AppIDs     []json.Number `json:"app_ids"`
}

type dslPeriod struct {
	Type        string   `json:"type"`
	Range       [2]int64 `json:"range"`
	Granularity string   `json:"granularity"`
	Timezone    string   `json:"timezone"`
}

type dslGroupV2 struct {
	PropertyType string `json:"property_type"`
	PropertyName string `json:"property_name"`
}

type dslQuery struct {
	EventType      string         `json:"event_type"`
	EventName      string         `json:"event_name"`
	ShowName       string         `json:"show_name,omitempty"`
	ShowLabel      string         `json:"show_label"`
	EventIndicator string         `json:"event_indicator,omitempty"`
	GroupsV2       []dslGroupV2   `json:"groups_v2"`
	Filters        []any          `json:"filters"`
	MeasureInfo    map[string]any `json:"measure_info,omitempty"`
}

type dslContent struct {
	QueryType       string         `json:"query_type"`
	ProfileGroupsV2 []dslGroupV2   `json:"profile_groups_v2"`
	ProfileFilters  []any          `json:"profile_filters"`
	Orders          []any          `json:"orders"`
	Queries         [][]dslQuery   `json:"queries"`
	Option          map[string]any `json:"option"`
}

type analysisDSL struct {
	Version       int           `json:"version"`
	UseAppCloudID bool          `json:"use_app_cloud_id"`
	Resources     []dslResource `json:"resources"`
	Periods       []dslPeriod   `json:"periods"`
	Content       dslContent    `json:"content"`
}

// encodeAnalysisDSL binds the DSL to the configured project/app scope and the
// validated Asia/Shanghai date window.
func encodeAnalysisDSL(sc scope, window dateWindow, granularity string, content dslContent) ([]byte, error) {
	dsl := analysisDSL{
		Version:       3,
		UseAppCloudID: true,
		Resources: []dslResource{{
			ProjectIDs: []json.Number{json.Number(sc.projectID)},
			SubjectIDs: []int{1},
			AppIDs:     []json.Number{json.Number(sc.appID)},
		}},
		Periods: []dslPeriod{{
			Type:        "range",
			Range:       window.unixRange(),
			Granularity: granularity,
			Timezone:    shanghaiTimezone,
		}},
		Content: content,
	}
	body, err := common.Marshal(dsl)
	if err != nil {
		return nil, newCLIError(errCodeInvalidArgument, "failed to encode analysis DSL: %v", err)
	}
	return body, nil
}

func buildEventContent(eventName, indicator, group, groupType string) dslContent {
	indicatorValue, showName := "events", "总次数"
	if indicator == "uv" {
		indicatorValue, showName = "event_users", "总人数"
	}
	groups := []dslGroupV2{}
	if group != "" {
		groups = append(groups, dslGroupV2{PropertyType: groupType, PropertyName: group})
	}
	return dslContent{
		QueryType:       "event",
		ProfileGroupsV2: []dslGroupV2{},
		ProfileFilters:  []any{},
		Orders:          []any{},
		Queries: [][]dslQuery{{
			{
				EventType:      "origin",
				EventName:      eventName,
				ShowName:       showName,
				ShowLabel:      "A",
				EventIndicator: indicatorValue,
				GroupsV2:       groups,
				Filters:        []any{},
				MeasureInfo:    map[string]any{},
			},
		}},
		Option: map[string]any{
			"skip_cache":    false,
			"refresh_cache": false,
			"fusion":        false,
		},
	}
}

func buildFunnelContent(steps []string, windowDays int, group string) dslContent {
	profileGroups := []dslGroupV2{}
	if group != "" {
		profileGroups = append(profileGroups, dslGroupV2{PropertyType: "profile", PropertyName: group})
	}
	queries := make([]dslQuery, 0, len(steps))
	for i, step := range steps {
		queries = append(queries, dslQuery{
			EventType: "origin",
			EventName: step,
			ShowLabel: strconv.Itoa(i + 1),
			GroupsV2:  []dslGroupV2{},
			Filters:   []any{},
		})
	}
	return dslContent{
		QueryType:       "funnel",
		ProfileGroupsV2: profileGroups,
		ProfileFilters:  []any{},
		Orders:          []any{},
		Queries:         [][]dslQuery{queries},
		Option: map[string]any{
			"window_period":      windowDays,
			"window_period_type": "day",
			"fusion":             false,
			"refresh_cache":      false,
		},
	}
}

func buildRetentionContent(firstEvent, returnEvent string, days int) dslContent {
	return dslContent{
		QueryType:       "retention",
		ProfileGroupsV2: []dslGroupV2{},
		ProfileFilters:  []any{},
		Orders:          []any{},
		Queries: [][]dslQuery{{
			{
				EventType: "origin",
				EventName: firstEvent,
				ShowLabel: "A",
				GroupsV2:  []dslGroupV2{},
				Filters:   []any{},
			},
			{
				EventType: "origin",
				EventName: returnEvent,
				ShowLabel: "",
				GroupsV2:  []dslGroupV2{},
				Filters:   []any{},
			},
		}},
		Option: map[string]any{
			"retention_type":   "day",
			"retention_n_days": days,
			"fusion":           false,
			"refresh_cache":    false,
		},
	}
}

func isEventName(value string) bool {
	return identifierPattern.MatchString(value)
}

func isPropertyName(value string) bool {
	return identifierPattern.MatchString(value)
}

func parseFunnelSteps(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	steps := make([]string, 0, len(parts))
	for _, part := range parts {
		step := strings.TrimSpace(part)
		if step == "" {
			return nil, newCLIError(errCodeInvalidArgument, "--steps must not contain empty event names")
		}
		if !isEventName(step) {
			return nil, newCLIError(errCodeInvalidArgument, "invalid event name %q in --steps", step)
		}
		steps = append(steps, step)
	}
	if len(steps) < 2 {
		return nil, newCLIError(errCodeInvalidArgument, "--steps requires at least 2 events")
	}
	if len(steps) > 10 {
		return nil, newCLIError(errCodeInvalidArgument, "--steps supports at most 10 events, got %d", len(steps))
	}
	return steps, nil
}
