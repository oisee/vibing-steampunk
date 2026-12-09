package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
	"golang.org/x/sync/errgroup"
)

const (
	maxSourceBatchItems   = 20
	sourceBatchWorkers    = 4
	defaultSourceMaxLines = 200
	maxSourceBatchLines   = 500
)

type sourceBatchItem struct {
	Target    string `json:"target"`
	Parent    string `json:"parent"`
	Include   string `json:"include"`
	Method    string `json:"method"`
	StartLine *int   `json:"start_line"`
	MaxLines  *int   `json:"max_lines"`
}

type sourceBatchResult struct {
	Target     string  `json:"target"`
	Source     *string `json:"source,omitempty"`
	StartLine  int     `json:"start_line,omitempty"`
	TotalLines *int    `json:"total_lines,omitempty"`
	NextLine   int     `json:"next_line,omitempty"`
	Error      string  `json:"error,omitempty"`
}

func (s *Server) handleSourceBatch(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var objects []json.RawMessage
	encoded, err := json.Marshal(request.GetArguments()["objects"])
	if err != nil || json.Unmarshal(encoded, &objects) != nil || len(objects) == 0 || len(objects) > maxSourceBatchItems {
		return newToolResultError(fmt.Sprintf("objects must be an array of 1 to %d source descriptors", maxSourceBatchItems)), nil
	}

	results := make([]sourceBatchResult, len(objects))
	group, batchCtx := errgroup.WithContext(ctx)
	group.SetLimit(sourceBatchWorkers)
	for index, object := range objects {
		if batchCtx.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := batchCtx.Err(); err != nil {
				return err
			}
			results[index] = s.readSourceBatchItem(batchCtx, object)
			return batchCtx.Err()
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	output, err := json.Marshal(struct {
		Results []sourceBatchResult `json:"results"`
	}{Results: results})
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText(string(output)), nil
}

func (s *Server) readSourceBatchItem(ctx context.Context, object json.RawMessage) sourceBatchResult {
	var item sourceBatchItem
	decodeErr := json.Unmarshal(object, &item)
	result := sourceBatchResult{Target: item.Target}
	objectType, name := parseTarget(item.Target)
	start, count, err := item.lineRange()
	if decodeErr != nil {
		result.Error = "expected a source descriptor with string fields and integer line limits"
		return result
	}
	if err != nil {
		result.Error = err.Error()
		return result
	}
	switch objectType {
	case "PROG", "CLAS", "INTF", "FUNC", "INCL", "DDLS", "BDEF", "SRVD":
	default:
		result.Error = "target must be a PROG, CLAS, INTF, FUNC, INCL, DDLS, BDEF or SRVD source"
		return result
	}
	if name == "" {
		result.Error = "target must include the object name"
		return result
	}
	if (item.Include != "" || item.Method != "") && objectType != "CLAS" || item.Include != "" && item.Method != "" {
		result.Error = "include and method are mutually exclusive and only apply to CLAS"
		return result
	}
	if item.Parent != "" && objectType != "FUNC" {
		result.Error = "parent only applies to FUNC"
		return result
	}

	source, err := s.adtClient.GetSource(ctx, objectType, name, &adt.GetSourceOptions{
		Parent: item.Parent, Include: item.Include, Method: item.Method,
	})
	if err != nil {
		result.Error = err.Error()
		return result
	}
	lines := strings.SplitAfter(source, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	total := len(lines)
	if start > max(total, 1) {
		result.Error = fmt.Sprintf("start_line %d is beyond the %d-line source", start, total)
		return result
	}
	end := min(start-1+count, total)
	page := strings.Join(lines[start-1:end], "")
	result.Source, result.StartLine, result.TotalLines = &page, start, &total
	if end < total {
		result.NextLine = end + 1
	}
	return result
}

func (item sourceBatchItem) lineRange() (start, count int, err error) {
	start, count = 1, defaultSourceMaxLines
	if item.StartLine != nil {
		start = *item.StartLine
		if start < 1 {
			return 0, 0, errors.New("start_line must be at least 1")
		}
	}
	if item.MaxLines != nil {
		count = *item.MaxLines
		if count < 1 || count > maxSourceBatchLines {
			return 0, 0, fmt.Errorf("max_lines must be between 1 and %d", maxSourceBatchLines)
		}
	}
	return start, count, nil
}
