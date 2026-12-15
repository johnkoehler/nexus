package mockcrm

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"
)

// pageSize is the per-request page size; Mock CRM caps it at 500.
const pageSize = 100

// timeLayout is Mock CRM's fixed-width UTC timestamp format.
const timeLayout = "2006-01-02T15:04:05.000Z"

// getOne fetches /api/{resource}/{id}.
func getOne[T any](ctx context.Context, c *Client, resource, id string) (T, error) {
	var out T
	if err := c.do(ctx, http.MethodGet, "/api/"+resource+"/"+url.PathEscape(id), nil, nil, &out); err != nil {
		var zero T
		return zero, fmt.Errorf("get %s %s: %w", resource, id, err)
	}
	return out, nil
}

// listPage fetches one page of /api/{resource} updated strictly after since
// (zero since = everything).
func listPage[T any](ctx context.Context, c *Client, resource string, since time.Time, limit, offset int) ([]T, error) {
	q := url.Values{
		"limit":  {strconv.Itoa(limit)},
		"offset": {strconv.Itoa(offset)},
	}
	if !since.IsZero() {
		q.Set("updated_since", since.UTC().Format(timeLayout))
	}
	var out []T
	if err := c.do(ctx, http.MethodGet, "/api/"+resource, q, nil, &out); err != nil {
		return nil, fmt.Errorf("list %s: %w", resource, err)
	}
	return out, nil
}

// pollAll returns every record updated after since, across all pages,
// ordered oldest-update-first.
//
// Mock CRM pages by created_at, not updated_at, so the order the server
// returns is useless for advancing a cursor. Fetch every page, then sort
// here by (updatedAt, id). Timestamps are fixed-width UTC strings, so
// lexical order is chronological order.
func pollAll[T any](ctx context.Context, c *Client, resource string, since time.Time, key func(T) (updatedAt, id string)) ([]T, error) {
	var all []T
	for offset := 0; ; offset += pageSize {
		page, err := listPage[T](ctx, c, resource, since, pageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageSize {
			break
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		ui, ii := key(all[i])
		uj, ij := key(all[j])
		if ui != uj {
			return ui < uj
		}
		return ii < ij
	})
	return all, nil
}
