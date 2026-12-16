//nolint:errcheck // to ignore not checking err when defer resp.Body.Close()
package integration

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	paperHttp "github.com/paperstacks.io/paperstacks/internal/paper/http"
	stackHttp "github.com/paperstacks.io/paperstacks/internal/stack/http"
)

func TestIntegrationSearchPapersQueryParams(t *testing.T) {
	app := startApplication(t)

	type testCase struct {
		query             string
		sortBy            string
		page              int
		pageSize          int
		HTTPStatusCode    int
		expectedLen       int
		expectedFirstUUID string
	}

	tests := []testCase{
		// sort
		{query: "", sortBy: "-title", page: 0, pageSize: 100, HTTPStatusCode: http.StatusOK, expectedLen: 100, expectedFirstUUID: "a9d7c335"},
		{query: "", sortBy: "+title", page: 0, pageSize: 100, HTTPStatusCode: http.StatusOK, expectedLen: 100, expectedFirstUUID: "df34d6d8"},
		{query: "", sortBy: "-year", page: 0, pageSize: 100, HTTPStatusCode: http.StatusOK, expectedLen: 100, expectedFirstUUID: "67132cd6"},
		{query: "", sortBy: "+year", page: 0, pageSize: 100, HTTPStatusCode: http.StatusOK, expectedLen: 100, expectedFirstUUID: "5966a651"},
		// title
		{query: "we tried", sortBy: "", page: 1, pageSize: 0, HTTPStatusCode: http.StatusOK, expectedLen: 1, expectedFirstUUID: "3df8adca"},
		{query: "regression testing", sortBy: "", page: 1, pageSize: 0, HTTPStatusCode: http.StatusOK, expectedLen: 1, expectedFirstUUID: "55c2240f"},
		// keyword
		{query: "diversity sample", sortBy: "", page: 1, pageSize: 0, HTTPStatusCode: http.StatusOK, expectedLen: 1, expectedFirstUUID: "1fa1a590"},
		{query: "qualitative", sortBy: "", page: 1, pageSize: 100, HTTPStatusCode: http.StatusOK, expectedLen: 15, expectedFirstUUID: "734c9f00"},
		// pagignation
		{query: "gui", sortBy: "", page: 1, pageSize: 0, HTTPStatusCode: http.StatusOK, expectedLen: 10, expectedFirstUUID: "fee26da6"},
		{query: "gui", sortBy: "", page: 1, pageSize: 2, HTTPStatusCode: http.StatusOK, expectedLen: 2, expectedFirstUUID: "fee26da6"},
		{query: "gui", sortBy: "", page: 2, pageSize: 2, HTTPStatusCode: http.StatusOK, expectedLen: 2, expectedFirstUUID: "ce127349"},
		{query: "gui", sortBy: "", page: 1, pageSize: 3, HTTPStatusCode: http.StatusOK, expectedLen: 3, expectedFirstUUID: "fee26da6"},
		{query: "", sortBy: "", page: 5, pageSize: 100, HTTPStatusCode: http.StatusOK, expectedLen: 0, expectedFirstUUID: ""},
		// bad request
		{query: "gui", sortBy: "bad-sort", page: 1, pageSize: 0, HTTPStatusCode: http.StatusBadRequest, expectedLen: 1, expectedFirstUUID: ""},
	}

	for _, tc := range tests {
		t.Run(tc.query+"_"+tc.sortBy, func(t *testing.T) {
			u, err := url.Parse(app.baseURL + "/api/papers")
			if err != nil {
				t.Fatalf("failed to parse url: %v", err)
			}

			q := u.Query()
			if tc.query != "" {
				q.Set("q", tc.query)
			}
			if tc.sortBy != "" {
				q.Set("sortBy", tc.sortBy)
			}
			if tc.page > 0 {
				q.Set("page", strconv.Itoa(tc.page))
			}
			if tc.pageSize > 0 {
				q.Set("pageSize", strconv.Itoa(tc.pageSize))
			}
			u.RawQuery = q.Encode()

			resp := app.doGetRequest(t, u.String())
			defer resp.Body.Close()

			assertStatusCode(t, resp, tc.HTTPStatusCode)

			if tc.HTTPStatusCode != http.StatusOK {
				return
			}

			var papers []paperHttp.PaperResponse
			decodeJSON(t, resp, &papers)

			if tc.expectedLen >= 0 && len(papers) != tc.expectedLen {
				t.Fatalf("expected %d papers, got %d", tc.expectedLen, len(papers))
			}

			if tc.expectedFirstUUID == "" {
				return
			}

			if len(papers) == 0 {
				t.Fatalf("expected first UUID prefix %q but got empty result", tc.expectedFirstUUID)
			}

			if !strings.HasPrefix(papers[0].UUID, tc.expectedFirstUUID) {
				t.Fatalf("expected first UUID to start with %q, got %q", tc.expectedFirstUUID, papers[0].UUID)
			}
		})
	}
}

func TestIntegrationSearchPapersPaginationHeaders(t *testing.T) {
	app := startApplication(t)

	type testCase struct {
		name             string
		query            string
		sortBy           string
		page             int
		pageSize         int
		expectedPage     string
		expectedPageSize string
		expectedTotal    string
		expectedHasNext  string
	}

	tests := []testCase{
		{
			name:             "first page has next",
			query:            "gui",
			page:             1,
			pageSize:         50,
			expectedPage:     "1",
			expectedPageSize: "50",
			expectedTotal:    "63",
			expectedHasNext:  "true",
		},
		{
			name:             "second page has no next",
			query:            "gui",
			page:             2,
			pageSize:         50,
			expectedPage:     "2",
			expectedPageSize: "50",
			expectedTotal:    "63",
			expectedHasNext:  "false",
		},
		{
			name:             "defaults from service",
			query:            "gui",
			expectedPage:     "1",
			expectedPageSize: "10",
			expectedTotal:    "63",
			expectedHasNext:  "true",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(app.baseURL + "/api/papers")
			if err != nil {
				t.Fatalf("failed to parse url: %v", err)
			}

			q := u.Query()
			if tc.query != "" {
				q.Set("q", tc.query)
			}
			if tc.sortBy != "" {
				q.Set("sortBy", tc.sortBy)
			}
			if tc.page > 0 {
				q.Set("page", strconv.Itoa(tc.page))
			}
			if tc.pageSize > 0 {
				q.Set("pageSize", strconv.Itoa(tc.pageSize))
			}
			u.RawQuery = q.Encode()

			resp := app.doGetRequest(t, u.String())
			defer resp.Body.Close()

			assertStatusCode(t, resp, http.StatusOK)

			if got := resp.Header.Get("X-Page"); got != tc.expectedPage {
				t.Fatalf("expected X-Page %q, got %q", tc.expectedPage, got)
			}
			if got := resp.Header.Get("X-Page-Size"); got != tc.expectedPageSize {
				t.Fatalf("expected X-Page-Size %q, got %q", tc.expectedPageSize, got)
			}
			if got := resp.Header.Get("X-Total-Count"); got != tc.expectedTotal {
				t.Fatalf("expected X-Total-Count %q, got %q", tc.expectedTotal, got)
			}
			if got := resp.Header.Get("X-Has-Next"); got != tc.expectedHasNext {
				t.Fatalf("expected X-Has-Next %q, got %q", tc.expectedHasNext, got)
			}

			exposed := resp.Header.Get("Access-Control-Expose-Headers")
			for _, key := range []string{"X-Page", "X-Page-Size", "X-Total-Count", "X-Has-Next"} {
				if !strings.Contains(exposed, key) {
					t.Fatalf("expected Access-Control-Expose-Headers to contain %q, got %q", key, exposed)
				}
			}
		})
	}
}

func TestIntegrationListPapers(t *testing.T) {
	app := startApplication(t)

	endpoint := app.baseURL + "/api/papers"
	resp := app.doGetRequest(t, endpoint)
	defer resp.Body.Close()

	assertStatusCode(t, resp, http.StatusOK)

	var papers []paperHttp.PaperResponse
	decodeJSON(t, resp, &papers)

	if len(papers) < 4 {
		t.Errorf("expected at least %d papers, got %d", 4, len(papers))
	}
}

func TestIntegrationGetPaperByUUID(t *testing.T) {
	app := startApplication(t)

	uuid := "36583bb4-8cdc-554e-bcf5-f67b60d0b290"
	endpoint := app.baseURL + "/api/papers/" + uuid
	resp := app.doGetRequest(t, endpoint)
	defer resp.Body.Close()

	assertStatusCode(t, resp, http.StatusOK)

	var paper paperHttp.PaperResponse
	decodeJSON(t, resp, &paper)

	if paper.UUID != uuid {
		t.Fatalf("expected paper to have UUID %s, got %s", uuid, paper.UUID)
	}
}

func TestIntegrationStackPaperTimestamps(t *testing.T) {
	app := startApplication(t)
	const stackUUID = "9e1a819a-24ab-47b6-be29-92b49325e4c2"
	const paperUUID = "0f324174-926b-585d-b121-3a1e3f7fee0b"
	endpoint := app.baseURL + "/api/papers/" + paperUUID
	resp := app.doGetRequest(t, endpoint)
	defer resp.Body.Close()
	assertStatusCodeFatal(t, resp, http.StatusOK)
	var original paperHttp.PaperResponse
	decodeJSON(t, resp, &original)

	resp = app.doPutRequest(t, endpoint, paperHttp.PaperRequest{
		UUID: paperUUID, DOI: original.DOI, Title: original.Title, Type: original.Type,
	})
	defer resp.Body.Close()
	assertStatusCodeFatal(t, resp, http.StatusNoContent)

	resp = app.doGetRequest(t, app.baseURL+"/api/stacks?sortBy=name")
	defer resp.Body.Close()
	assertStatusCodeFatal(t, resp, http.StatusOK)
	var stacks []stackHttp.StackResponse
	decodeJSON(t, resp, &stacks)
	for _, stack := range stacks {
		if stack.UUID != stackUUID {
			continue
		}
		for _, paper := range stack.Papers {
			if paper.UUID == paperUUID {
				if original.Owner.ExternalID == "" || paper.Owner != original.Owner {
					t.Fatalf("stack paper owner = %+v, original = %+v", paper.Owner, original.Owner)
				}
				if original.CreatedAt.IsZero() || !paper.CreatedAt.Equal(original.CreatedAt) || !paper.UpdatedAt.After(original.UpdatedAt) {
					t.Fatalf("stack paper timestamps = %v, %v; original = %v, %v", paper.CreatedAt, paper.UpdatedAt, original.CreatedAt, original.UpdatedAt)
				}
				return
			}
		}
	}
	t.Fatalf("paper %s missing from stack %s", paperUUID, stackUUID)
}

func TestIntegrationDeletePaper(t *testing.T) {
	app := startApplication(t)

	uuid := "0f324174-926b-585d-b121-3a1e3f7fee0b"
	endpoint := app.baseURL + "/api/papers/" + uuid
	resp := app.doDeleteRequest(t, endpoint)
	assertStatusCode(t, resp, http.StatusNoContent)

	resp = app.doGetRequest(t, endpoint)
	assertStatusCode(t, resp, http.StatusNotFound)
}

func TestIntegrationSavePaper(t *testing.T) {
	app := startApplication(t)

	paper := paperHttp.PaperRequest{
		DOI:             "10.1109/some_DOI",
		Title:           "Test article",
		PublicationDate: paperHttp.PublicationDate{Year: 2026, Month: 8, Day: 13},
		Type:            "journal-article",
		Metadata: paperHttp.MetadataRequest{
			JournalTitle:  "Journal Title",
			JournalAbbrev: "J. Title",
			BookTitle:     "Book Title",
			SeriesTitle:   "Series Title",
			EventTitle:    "Conference Title",
			EventPlace:    "Gothenburg",
			Institution:   "Example University",
			ISSN:          []string{" 1234-5678 ", "8765-4321"},
		},
	}
	endpoint := app.baseURL + "/api/papers"
	// A client-supplied owner must never override the authenticated session.
	resp := app.doPostRequest(t, endpoint, struct {
		paperHttp.PaperRequest
		Owner paperHttp.OwnerResponse `json:"owner"`
	}{paper, paperHttp.OwnerResponse{ExternalID: "other-user"}})
	defer resp.Body.Close()
	assertStatusCode(t, resp, http.StatusCreated)

	loc := resp.Header.Get("location")
	if loc == "" {
		t.Fatal("expected location header to be not empty")
	}

	var created paperHttp.PaperResponse
	decodeJSON(t, resp, &created)
	if created.Owner.ExternalID != "paper-owner" {
		t.Fatalf("owner = %+v", created.Owner)
	}
	if created.UUID == "" {
		t.Fatal("expected UUID to be not empty")
	}
	if created.CreatedAt.IsZero() || !created.UpdatedAt.Equal(created.CreatedAt) {
		t.Fatalf("created timestamps = %v, %v", created.CreatedAt, created.UpdatedAt)
	}

	if created.PublicationDate != paper.PublicationDate {
		t.Fatalf("created publication date = %#v, want %#v", created.PublicationDate, paper.PublicationDate)
	}

	if created.Type != paper.Type {
		t.Fatalf("created publication type = %q, want %q", created.Type, paper.Type)
	}

	if got, want := created.Metadata.ISSN, []string{"1234-5678", "8765-4321"}; !slices.Equal(got, want) {
		t.Fatalf("created ISSN = %q, want %q", got, want)
	}

	for _, field := range []struct {
		name string
		got  string
		want string
	}{
		{name: "journal title", got: created.Metadata.JournalTitle, want: paper.Metadata.JournalTitle},
		{name: "journal abbreviation", got: created.Metadata.JournalAbbrev, want: paper.Metadata.JournalAbbrev},
		{name: "book title", got: created.Metadata.BookTitle, want: paper.Metadata.BookTitle},
		{name: "series title", got: created.Metadata.SeriesTitle, want: paper.Metadata.SeriesTitle},
		{name: "event title", got: created.Metadata.EventTitle, want: paper.Metadata.EventTitle},
		{name: "event place", got: created.Metadata.EventPlace, want: paper.Metadata.EventPlace},
		{name: "institution", got: created.Metadata.Institution, want: paper.Metadata.Institution},
	} {
		if field.got != field.want {
			t.Errorf("created metadata %s = %q, want %q", field.name, field.got, field.want)
		}
	}
}

func TestCreatePaperRequiresSession(t *testing.T) {
	app := startApplication(t)
	resp := app.doRequest(t, http.MethodPost, app.baseURL+"/api/papers", nil, nil)
	defer resp.Body.Close()
	assertStatusCode(t, resp, http.StatusUnauthorized)
}

func TestPaperOwnerIsolation(t *testing.T) {
	app := startApplication(t)
	const body = `{"doi":"10.1234/independent","title":"My copy","type":"journal-article","pdf_storage_key":"other.pdf"}`
	request := func(token, method, path, body string, want int) paperHttp.PaperResponse {
		t.Helper()
		headers := map[string]string{"Content-Type": "application/json"}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		resp := app.doRequest(t, method, app.baseURL+"/api/"+path, strings.NewReader(body), headers)
		defer resp.Body.Close()
		assertStatusCodeFatal(t, resp, want)
		var p paperHttp.PaperResponse
		if want == 200 || want == 201 {
			decodeJSON(t, resp, &p)
		}
		return p
	}
	const lookup = "papers/doi/10.1234/independent"
	a := request("test-token", "POST", "papers", body, 201)
	request("test-token", "POST", "papers", body, 409)
	request("", "GET", lookup, "", 401)
	request("demo-token", "GET", lookup, "", 404)
	b := request("demo-token", "POST", "papers", body, 201)
	if a.UUID == b.UUID || a.Owner == b.Owner || a.PDFStorageKey != "" {
		t.Fatal("expected independent copies with no client-supplied key")
	}
	for token, want := range map[string]string{"test-token": a.UUID, "demo-token": b.UUID} {
		if got := request(token, "GET", lookup, "", 200); got.UUID != want {
			t.Fatalf("lookup returned %q, want %q", got.UUID, want)
		}
	}
	path := "papers/" + a.UUID
	edit := `{"uuid":"` + a.UUID + `","doi":"10.1234/independent","title":"Changed","owner":{"external_id":"paper-owner"}}`
	for _, method := range []string{"PUT", "DELETE"} {
		request("", method, path, edit, 401)
		request("demo-token", method, path, edit, 403)
	}
	const stack = "stacks/9e1a819a-24ab-47b6-be29-92b49325e4c2/papers/"
	request("demo-token", "POST", stack+a.UUID, "", 403)
	request("test-token", "POST", stack+a.UUID, "", 403)
	request("demo-token", "POST", stack+b.UUID, "", 204)
	if got := request("", "GET", path, "", 200); got.Title != a.Title || got.Owner != a.Owner || !got.UpdatedAt.Equal(a.UpdatedAt) {
		t.Fatal("rejected update modified paper")
	}
	request("test-token", "DELETE", path, "", 204)
	request("demo-token", "GET", lookup, "", 200)
}
