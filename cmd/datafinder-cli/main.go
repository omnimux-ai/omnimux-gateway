package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const usageText = `datafinder-cli — read-only Volcengine DataFinder OpenAPI client

Usage:
  datafinder-cli <command> [flags]

Commands:
  meta        --kind <events|user_profiles|params> [--limit 100]
  dashboards
  report      --id <report_id> [--count 30]
  event       --name <event_name> [--indicator pv|uv] --start YYYY-MM-DD --end YYYY-MM-DD
              [--granularity day|hour] [--group <prop>] [--group-type event_param|common_param|profile]
  funnel      --steps <e1,e2,...> --start YYYY-MM-DD --end YYYY-MM-DD [--window-days 1] [--group <prop>]
  retention   --first <event1> --return <event2> --start YYYY-MM-DD --end YYYY-MM-DD [--days 7]

Common flags (every command):
  --dry-run               print the sanitized request path and JSON body without sending a request
  --project-id <id>       optional echo of DATAFINDER_PROJECT_ID; any other value is rejected (OUT_OF_SCOPE)
  --app-id <id>           optional echo of DATAFINDER_APP_ID; any other value is rejected (OUT_OF_SCOPE)

Environment:
  DATAFINDER_AK, DATAFINDER_SK         credentials for live requests (never printed)
  DATAFINDER_PROJECT_ID, DATAFINDER_APP_ID  locked request scope
  DATAFINDER_API_HOST                  default https://analytics.volcengineapi.com
`

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

type errorOutput struct {
	Error *cliError `json:"error"`
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return fail(stderr, newCLIError(errCodeInvalidArgument, "missing subcommand; expected meta, dashboards, report, event, funnel, or retention"))
	}

	var err error
	switch args[0] {
	case "meta":
		err = runMeta(args[1:], getenv, stdout)
	case "dashboards":
		err = runDashboards(args[1:], getenv, stdout)
	case "report":
		err = runReport(args[1:], getenv, stdout)
	case "event":
		err = runEvent(args[1:], getenv, stdout)
	case "funnel":
		err = runFunnel(args[1:], getenv, stdout)
	case "retention":
		err = runRetention(args[1:], getenv, stdout)
	case "help", "-h", "--help":
		_, _ = io.WriteString(stdout, usageText)
	default:
		err = newCLIError(errCodeInvalidArgument, "unknown subcommand %q", args[0])
	}
	if err != nil {
		return fail(stderr, err)
	}
	return 0
}

func fail(stderr io.Writer, err error) int {
	var cliErr *cliError
	if !errors.As(err, &cliErr) {
		cliErr = newCLIError(errCodeInvalidConfig, "%v", err)
	}
	_ = writeJSON(stderr, errorOutput{Error: cliErr})
	return 1
}

func writeJSON(writer io.Writer, value any) error {
	encoded, err := common.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(writer, "%s\n", encoded)
	return err
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("datafinder-cli "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseFlags returns help=true after writing the flag usage to stdout when the
// user asked for help.
func parseFlags(fs *flag.FlagSet, args []string, stdout io.Writer) (bool, error) {
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintf(stdout, "Usage of %s:\n", fs.Name())
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
		return true, nil
	}
	if err != nil {
		return false, newCLIError(errCodeInvalidArgument, "%v", err)
	}
	if fs.NArg() > 0 {
		return false, newCLIError(errCodeInvalidArgument, "unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return false, nil
}

// addCommonFlags registers the dry-run and scope-echo flags on every
// subcommand. --project-id/--app-id default to the environment values; passing
// any other value (including an explicit empty string) is rejected later.
func addCommonFlags(fs *flag.FlagSet, getenv func(string) string) (dryRun *bool, projectID, appID *string) {
	dryRun = fs.Bool("dry-run", false, "print the sanitized request plan without sending a network request")
	projectID = fs.String("project-id", strings.TrimSpace(getenv(envProjectID)), "must equal DATAFINDER_PROJECT_ID")
	appID = fs.String("app-id", strings.TrimSpace(getenv(envAppID)), "must equal DATAFINDER_APP_ID")
	return dryRun, projectID, appID
}

type dryRunOutput struct {
	DryRun bool            `json:"dry_run"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Query  string          `json:"query,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// writeDryRun prints the request plan with no headers and no credentials.
func writeDryRun(stdout io.Writer, plan requestPlan) error {
	output := dryRunOutput{
		DryRun: true,
		Method: plan.method,
		Path:   plan.path,
		Query:  plan.query,
	}
	if plan.body != nil {
		output.Body = json.RawMessage(plan.body)
	}
	return writeJSON(stdout, output)
}

func runMeta(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := newFlagSet("meta")
	dryRun, projectFlag, appFlag := addCommonFlags(fs, getenv)
	kind := fs.String("kind", "", "metadata kind: events|user_profiles|params")
	limit := fs.Int("limit", 100, "maximum number of metadata items to return (1-1000)")
	help, err := parseFlags(fs, args, stdout)
	if err != nil || help {
		return err
	}
	if !slices.Contains([]string{"events", "user_profiles", "params"}, *kind) {
		return newCLIError(errCodeInvalidArgument, "--kind must be one of events, user_profiles, params")
	}
	if *limit < 1 || *limit > 1000 {
		return newCLIError(errCodeInvalidArgument, "--limit must be between 1 and 1000")
	}
	sc, err := resolveScope(getenv, *projectFlag, *appFlag)
	if err != nil {
		return err
	}
	plan := planMeta(sc, *kind)
	if *dryRun {
		return writeDryRun(stdout, plan)
	}
	client, err := newDataFinderClient(getenv, sc)
	if err != nil {
		return err
	}
	raw, err := client.send(context.Background(), plan)
	if err != nil {
		return err
	}
	items := []json.RawMessage{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := common.Unmarshal(trimmed, &items); err != nil {
			return newCLIError(errCodeInvalidResponse, "metadata data is not an array")
		}
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	total := len(items)
	if len(items) > *limit {
		items = items[:*limit]
	}
	return writeJSON(stdout, metaOutput{
		Kind:     *kind,
		Total:    total,
		Returned: len(items),
		Items:    items,
	})
}

type metaOutput struct {
	Kind     string            `json:"kind"`
	Total    int               `json:"total"`
	Returned int               `json:"returned"`
	Items    []json.RawMessage `json:"items"`
}

// jsonID keeps a numeric JSON ID token as its exact decimal text. Unmarshaling
// into float64 would silently round 16-20 digit DataFinder IDs.
type jsonID struct {
	value string
	set   bool
}

func (id *jsonID) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var text string
		if err := common.Unmarshal(trimmed, &text); err != nil {
			return err
		}
		id.value = text
		id.set = true
		return nil
	}
	id.value = string(trimmed)
	id.set = true
	return nil
}

type dashboardRow struct {
	DashboardID jsonID `json:"dashboard_id"`
	Name        string `json:"name"`
}

type dashboardSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type dashboardsOutput struct {
	Dashboards []dashboardSummary `json:"dashboards"`
}

func runDashboards(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := newFlagSet("dashboards")
	dryRun, projectFlag, appFlag := addCommonFlags(fs, getenv)
	help, err := parseFlags(fs, args, stdout)
	if err != nil || help {
		return err
	}
	sc, err := resolveScope(getenv, *projectFlag, *appFlag)
	if err != nil {
		return err
	}
	plan := planDashboards(sc)
	if *dryRun {
		return writeDryRun(stdout, plan)
	}
	client, err := newDataFinderClient(getenv, sc)
	if err != nil {
		return err
	}
	raw, err := client.send(context.Background(), plan)
	if err != nil {
		return err
	}
	rows := []dashboardRow{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := common.Unmarshal(trimmed, &rows); err != nil {
			return newCLIError(errCodeInvalidResponse, "dashboards data is not an array")
		}
	}
	output := dashboardsOutput{Dashboards: make([]dashboardSummary, 0, len(rows))}
	for _, row := range rows {
		if !row.DashboardID.set || !isNumericID(row.DashboardID.value) {
			return newCLIError(errCodeInvalidResponse, "dashboard entry has a missing or non-numeric dashboard_id")
		}
		output.Dashboards = append(output.Dashboards, dashboardSummary{ID: row.DashboardID.value, Name: row.Name})
	}
	return writeJSON(stdout, output)
}

type reportOutput struct {
	ReportID string          `json:"report_id"`
	Data     json.RawMessage `json:"data"`
}

func runReport(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := newFlagSet("report")
	dryRun, projectFlag, appFlag := addCommonFlags(fs, getenv)
	reportID := fs.String("id", "", "report ID as a full digit string (1-20 digits)")
	count := fs.Int("count", 30, "maximum number of report rows per block (1-1000)")
	help, err := parseFlags(fs, args, stdout)
	if err != nil || help {
		return err
	}
	if !isNumericID(*reportID) {
		return newCLIError(errCodeInvalidArgument, "--id must be a full numeric report ID (1-20 digits)")
	}
	if *count < 1 || *count > 1000 {
		return newCLIError(errCodeInvalidArgument, "--count must be between 1 and 1000")
	}
	sc, err := resolveScope(getenv, *projectFlag, *appFlag)
	if err != nil {
		return err
	}
	plan := planReport(sc, *reportID, *count)
	if *dryRun {
		return writeDryRun(stdout, plan)
	}
	client, err := newDataFinderClient(getenv, sc)
	if err != nil {
		return err
	}
	raw, err := client.send(context.Background(), plan)
	if err != nil {
		return err
	}
	return writeJSON(stdout, reportOutput{ReportID: *reportID, Data: raw})
}

type analysisOutput struct {
	QueryType string          `json:"query_type"`
	Data      json.RawMessage `json:"data"`
}

func runEvent(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := newFlagSet("event")
	dryRun, projectFlag, appFlag := addCommonFlags(fs, getenv)
	name := fs.String("name", "", "event name")
	indicator := fs.String("indicator", "pv", "event indicator: pv|uv")
	start := fs.String("start", "", "start date YYYY-MM-DD (Asia/Shanghai)")
	end := fs.String("end", "", "end date YYYY-MM-DD (Asia/Shanghai)")
	granularity := fs.String("granularity", "day", "time granularity: day|hour")
	group := fs.String("group", "", "optional grouping property")
	groupType := fs.String("group-type", "event_param", "grouping property type: event_param|common_param|profile")
	help, err := parseFlags(fs, args, stdout)
	if err != nil || help {
		return err
	}
	if !isIdentifier(*name) {
		return newCLIError(errCodeInvalidArgument, "--name must be a valid event name")
	}
	if *indicator != "pv" && *indicator != "uv" {
		return newCLIError(errCodeInvalidArgument, "--indicator must be pv or uv")
	}
	if *granularity != "day" && *granularity != "hour" {
		return newCLIError(errCodeInvalidArgument, "--granularity must be day or hour")
	}
	if *groupType != "event_param" && *groupType != "common_param" && *groupType != "profile" {
		return newCLIError(errCodeInvalidArgument, "--group-type must be event_param, common_param, or profile")
	}
	if *group != "" && !isIdentifier(*group) {
		return newCLIError(errCodeInvalidArgument, "--group must be a valid property name")
	}
	window, err := parseDateWindow(*start, *end)
	if err != nil {
		return err
	}
	sc, err := resolveScope(getenv, *projectFlag, *appFlag)
	if err != nil {
		return err
	}
	content := buildEventContent(*name, *indicator, *group, *groupType)
	body, err := encodeAnalysisDSL(sc, window, *granularity, content)
	if err != nil {
		return err
	}
	return executeAnalysis(stdout, getenv, sc, *dryRun, "event", body)
}

func runFunnel(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := newFlagSet("funnel")
	dryRun, projectFlag, appFlag := addCommonFlags(fs, getenv)
	stepsRaw := fs.String("steps", "", "comma-separated event names (2-10 steps)")
	start := fs.String("start", "", "start date YYYY-MM-DD (Asia/Shanghai)")
	end := fs.String("end", "", "end date YYYY-MM-DD (Asia/Shanghai)")
	windowDays := fs.Int("window-days", 1, "conversion window in days (1-365)")
	group := fs.String("group", "", "optional profile grouping property")
	help, err := parseFlags(fs, args, stdout)
	if err != nil || help {
		return err
	}
	steps, err := parseFunnelSteps(*stepsRaw)
	if err != nil {
		return err
	}
	if *windowDays < 1 || *windowDays > 365 {
		return newCLIError(errCodeInvalidArgument, "--window-days must be between 1 and 365")
	}
	if *group != "" && !isIdentifier(*group) {
		return newCLIError(errCodeInvalidArgument, "--group must be a valid property name")
	}
	window, err := parseDateWindow(*start, *end)
	if err != nil {
		return err
	}
	sc, err := resolveScope(getenv, *projectFlag, *appFlag)
	if err != nil {
		return err
	}
	content := buildFunnelContent(steps, *windowDays, *group)
	body, err := encodeAnalysisDSL(sc, window, "day", content)
	if err != nil {
		return err
	}
	return executeAnalysis(stdout, getenv, sc, *dryRun, "funnel", body)
}

func runRetention(args []string, getenv func(string) string, stdout io.Writer) error {
	fs := newFlagSet("retention")
	dryRun, projectFlag, appFlag := addCommonFlags(fs, getenv)
	first := fs.String("first", "", "first event name")
	returnEvent := fs.String("return", "", "return event name")
	start := fs.String("start", "", "start date YYYY-MM-DD (Asia/Shanghai)")
	end := fs.String("end", "", "end date YYYY-MM-DD (Asia/Shanghai)")
	days := fs.Int("days", 7, "retention window in days (1-365)")
	help, err := parseFlags(fs, args, stdout)
	if err != nil || help {
		return err
	}
	if !isIdentifier(*first) || !isIdentifier(*returnEvent) {
		return newCLIError(errCodeInvalidArgument, "--first and --return must be valid event names")
	}
	if *days < 1 || *days > 365 {
		return newCLIError(errCodeInvalidArgument, "--days must be between 1 and 365")
	}
	window, err := parseDateWindow(*start, *end)
	if err != nil {
		return err
	}
	sc, err := resolveScope(getenv, *projectFlag, *appFlag)
	if err != nil {
		return err
	}
	content := buildRetentionContent(*first, *returnEvent, *days)
	body, err := encodeAnalysisDSL(sc, window, "day", content)
	if err != nil {
		return err
	}
	return executeAnalysis(stdout, getenv, sc, *dryRun, "retention", body)
}

func executeAnalysis(stdout io.Writer, getenv func(string) string, sc scope, dryRun bool, queryType string, body []byte) error {
	plan := planAnalysis(sc, body)
	if dryRun {
		return writeDryRun(stdout, plan)
	}
	client, err := newDataFinderClient(getenv, sc)
	if err != nil {
		return err
	}
	raw, err := client.send(context.Background(), plan)
	if err != nil {
		return err
	}
	return writeJSON(stdout, analysisOutput{QueryType: queryType, Data: raw})
}
