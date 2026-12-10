package leet

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observability"
)

// ErrRemoteNotAvailable is the error of a query that does not read W&B
// URLs yet.
var ErrRemoteNotAvailable = &QueryError{
	Code:    "not_available",
	Message: "remote runs come in the next release",
}

// ListRemoteRuns writes the runs of the W&B project params names, newest
// first, as the leet.runs/1 object of ListRuns read from the W&B server.
func ListRemoteRuns(params *RemoteRunParams, q RunsQuery, w io.Writer) error {
	clients, err := newRemoteClients(params.BaseURL, observability.NewNoOpLogger())
	if err != nil {
		return err
	}
	return listRemoteRuns(clients, params, q, w)
}

// remoteRunsScanLimit is how many of a project's newest runs one listing
// checks against the filter, which is applied to the fetched runs.
const remoteRunsScanLimit = 2000

func remoteContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

// remoteURL returns the canonical URL of the project, or of the run when
// runID is set.
func (p *RemoteRunParams) remoteURL(runID string) string {
	url := p.BaseURL + "/" + p.Entity + "/" + p.Project
	if runID != "" {
		url += "/runs/" + runID
	}
	return url
}

// remoteSource returns the source field of a query object for a remote
// project, or run when runID is set.
func (p *RemoteRunParams) remoteSource(runID string) map[string]any {
	return map[string]any{
		"kind":    "remote",
		"path":    nil,
		"url":     p.remoteURL(runID),
		"entity":  p.Entity,
		"project": p.Project,
		"run_id":  orNil(runID),
	}
}

func listRemoteRuns(c *remoteClients, params *RemoteRunParams, q RunsQuery, w io.Writer) error {
	if err := q.validate(); err != nil {
		return err
	}
	switch {
	case params.RunID != "":
		return badRequest("a project URL is required")
	case len(q.SummaryKeys) > 0:
		return &QueryError{
			Code: "not_available",
			Message: "summary keys are not listed for remote projects yet;" +
				" read the run's summary instead",
		}
	}
	limit := cmp.Or(q.Limit, defaultRunsLimit)
	scan, scanned, more, err := scanRemoteRuns(c, params, q, limit)
	if err != nil {
		return err
	}
	infos := scan.infos

	runs := make([]any, 0, min(limit, len(infos)))
	for _, info := range infos[:min(limit, len(infos))] {
		runs = append(runs, info.listingJSON())
	}
	warnings := []string{}
	if more {
		warnings = append(warnings, fmt.Sprintf(
			"checked the newest %d runs of the project; older runs may match too", scanned))
	}
	return encodeJSON(w, map[string]any{
		"schema":       "leet.runs/1",
		"source":       params.remoteSource(""),
		"runs":         runs,
		"total":        len(infos),
		"states":       scan.states,
		"runs_scanned": scanned,
		"truncated":    more || len(infos) > len(runs),
		"warnings":     warnings,
	}, "")
}

// remoteRunScan collects the runs of a project that a query lists.
type remoteRunScan struct {
	q      RunsQuery
	query  runFilterQuery
	seen   map[string]bool
	infos  []*RunInfo
	states map[string]int
}

// add counts a run that the filter matches under its state and keeps it
// when q.State lists that state. It skips a run it has seen: paging
// repeats runs when new ones are created meanwhile.
func (s *remoteRunScan) add(info *RunInfo) {
	if s.seen[info.runId] {
		return
	}
	s.seen[info.runId] = true
	if !s.query.Match(buildWorkspaceRunFilterData(info.runId, info.runMsg())) {
		return
	}
	state := strings.ToLower(info.runState.String())
	s.states[state]++
	if s.q.lists(state) {
		s.infos = append(s.infos, info)
	}
}

// scanRemoteRuns pages through a project newest first until it has limit
// runs that q lists, has checked remoteRunsScanLimit runs, or reaches the
// end. It returns how many runs it checked and whether it stopped before
// the end.
func scanRemoteRuns(
	c *remoteClients,
	params *RemoteRunParams,
	q RunsQuery,
	limit int,
) (scan *remoteRunScan, scanned int, more bool, err error) {
	scan = &remoteRunScan{
		q: q, query: q.filter(), seen: make(map[string]bool), states: make(map[string]int),
	}
	logger := observability.NewNoOpLogger()
	var cursor *string
	for {
		ctx, cancel := remoteContext()
		first, order := remoteRunsPageSize, "-created_at"
		response, err := gql.QueryProjectRuns(
			ctx, c.graphql, params.Entity, params.Project, &first, &order, cursor)
		cancel()
		if err != nil {
			return nil, 0, false, err
		}
		if response.Project == nil || response.Project.Runs == nil {
			return nil, 0, false, &QueryError{
				Code: "run_not_found",
				Message: fmt.Sprintf("project %s/%s not found or not readable with the"+
					" configured API key", params.Entity, params.Project),
			}
		}
		page := response.Project.Runs
		scanned += len(page.Edges)
		for i := range page.Edges {
			scan.add(newRunInfo(params.Entity, params.Project, &page.Edges[i].Node.LeetRun, logger))
		}
		cursor = page.PageInfo.EndCursor
		if !page.PageInfo.HasNextPage || cursor == nil || *cursor == "" {
			return scan, scanned, false, nil
		}
		if len(scan.infos) >= limit || scanned >= remoteRunsScanLimit {
			return scan, scanned, true, nil
		}
	}
}

// listingJSON returns the run in the run shape of leet.runs/1.
func (ri *RunInfo) listingJSON() map[string]any {
	return map[string]any{
		"run_key":      nil,
		"run_id":       ri.runId,
		"name":         cmp.Or(ri.displayName, ri.runId),
		"entity":       ri.entity,
		"project":      ri.project,
		"state":        strings.ToLower(ri.runState.String()),
		"state_detail": ri.state,
		"start_time":   rfc3339OrNil(ri.createdAt),
		"last_write":   rfc3339OrNil(ri.heartbeatAt),
		"exit_code":    nil,
		"step":         nil,
		"tags":         append([]string{}, ri.tags...),
		"notes":        orNil(ri.notes),
		"file":         nil,
		"selected":     false,
		"pinned":       false,
	}
}
