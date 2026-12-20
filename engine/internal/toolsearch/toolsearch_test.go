package toolsearch

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func savedTools(t *testing.T) []Doc {
	t.Helper()
	var docs []Doc
	for _, server := range []string{"github", "supabase", "vercel"} {
		raw, err := os.ReadFile("testdata/" + server + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		}
		if err := json.Unmarshal(raw, &tools); err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			docs = append(docs, Doc{Name: server + "__" + tool.Name, Group: server, Title: tool.Name,
				Description: tool.Description, Parameters: string(tool.Parameters)})
		}
	}
	return docs
}

type request struct {
	words string
	right []string
}

func found(hits []Hit, right []string, n int) bool {
	for i, h := range hits {
		if i < n && slices.Contains(right, h.Name) {
			return true
		}
	}
	return false
}

func score(x *Index, requests []request, n int) (int, []string) {
	right := 0
	var missed []string
	for _, r := range requests {
		hits := x.Search(r.words, n, nil)
		if found(hits, r.right, n) {
			right++
			continue
		}
		var got []string
		for _, h := range hits {
			got = append(got, h.Name)
		}
		missed = append(missed, fmt.Sprintf("%q → %v", r.words, got))
	}
	return right, missed
}

func TestTheModelsSearchesFindTheRightTool(t *testing.T) {
	x := Build(savedTools(t))
	requests := []request{
		{"github list open issues", []string{"github__list_issues", "github__search_issues"}},
		{"github create issue", []string{"github__issue_write"}},
		{"comment on a github issue", []string{"github__add_issue_comment"}},
		{"github open pull requests", []string{"github__list_pull_requests", "github__search_pull_requests"}},
		{"merge pull request", []string{"github__merge_pull_request"}},
		{"create pull request", []string{"github__create_pull_request"}},
		{"review a pull request", []string{"github__pull_request_review_write", "github__request_copilot_review", "github__pull_request_read"}},
		{"read a file in a repository", []string{"github__get_file_contents"}},
		{"change a file and commit it", []string{"github__create_or_update_file", "github__push_files"}},
		{"create a new branch in github", []string{"github__create_branch"}},
		{"recent commits", []string{"github__list_commits", "github__search_commits"}},
		{"latest release version", []string{"github__get_latest_release", "github__list_releases"}},
		{"search code for a function", []string{"github__search_code"}},
		{"who can access the repository collaborators", []string{"github__list_repository_collaborators"}},
		{"members of my team", []string{"github__get_team_members", "github__get_teams"}},
		{"fork a repository", []string{"github__fork_repository"}},
		{"scan for leaked secrets", []string{"github__run_secret_scanning"}},
		{"supabase run sql query", []string{"supabase__execute_sql"}},
		{"database tables", []string{"supabase__list_tables"}},
		{"apply a database migration", []string{"supabase__apply_migration"}},
		{"list migrations", []string{"supabase__list_migrations"}},
		{"supabase logs errors", []string{"supabase__query_logs", "supabase__get_issues"}},
		{"security and performance advisors", []string{"supabase__get_advisors"}},
		{"deploy edge function", []string{"supabase__deploy_edge_function"}},
		{"supabase project url", []string{"supabase__get_project_url"}},
		{"api keys of the project", []string{"supabase__get_publishable_keys"}},
		{"typescript types for the database", []string{"supabase__generate_typescript_types"}},
		{"pause the supabase project", []string{"supabase__pause_project"}},
		{"create a development branch of the database", []string{"supabase__create_branch"}},
		{"supabase documentation", []string{"supabase__search_docs"}},
		{"how much does a new project cost", []string{"supabase__get_cost", "supabase__confirm_cost"}},
		{"postgres extensions installed", []string{"supabase__list_extensions"}},
		{"vercel latest deployments", []string{"vercel__list_deployments"}},
		{"vercel runtime logs errors", []string{"vercel__get_runtime_logs"}},
		{"build log of the failed deployment", []string{"vercel__ui_get_build_log_excerpt", "vercel__list_deployment_events"}},
		{"roll back to the previous deployment", []string{"vercel__request_rollback"}},
		{"promote a deployment to production", []string{"vercel__request_promote"}},
		{"cancel the deployment", []string{"vercel__cancel_deployment"}},
		{"domain dns configuration", []string{"vercel__get_domain_config"}},
		{"domains of the vercel project", []string{"vercel__list_project_domains", "vercel__list_domains", "vercel__get_domain_project_domains"}},
		{"is this domain available to buy", []string{"vercel__get_domain_availability", "vercel__get_domain_price"}},
		{"project environment variables", []string{"vercel__filter_project_envs", "vercel__get_project_env"}},
		{"firewall rules", []string{"vercel__get_firewall_config"}},
		{"vercel projects", []string{"vercel__list_projects"}},
	}
	right, missed := score(x, requests, 5)
	rate := float64(right) / float64(len(requests))
	t.Logf("model searches: %d of %d right in the first 5 (%.0f%%)", right, len(requests), rate*100)
	for _, m := range missed {
		t.Logf("  missed %s", m)
	}
	if rate < 0.9 {
		t.Fatalf("only %.0f%% found the right tool in the first 5; at least 90%% is needed", rate*100)
	}
}

func TestWhatPeopleTypeIsMeasured(t *testing.T) {
	x := Build(savedTools(t))
	requests := []request{
		{"what issues are still open on my repo?", []string{"github__list_issues", "github__search_issues"}},
		{"can you merge the PR for the login fix", []string{"github__merge_pull_request"}},
		{"which pull requests are waiting for me", []string{"github__list_pull_requests", "github__search_pull_requests"}},
		{"open a bug report about the checkout page", []string{"github__issue_write"}},
		{"what changed in the last few commits", []string{"github__list_commits", "github__search_commits", "github__get_commit"}},
		{"show me the readme file", []string{"github__get_file_contents"}},
		{"what's in my database", []string{"supabase__list_tables", "supabase__execute_sql"}},
		{"how many people signed up this week", []string{"supabase__execute_sql"}},
		{"are there any errors in the logs", []string{"supabase__query_logs", "supabase__get_issues"}},
		{"is my database secure", []string{"supabase__get_advisors"}},
		{"add a column to the users table", []string{"supabase__apply_migration", "supabase__execute_sql"}},
		{"what is the url of my project", []string{"supabase__get_project_url"}},
		{"what's the latest version we released", []string{"github__get_latest_release", "github__list_releases"}},
		{"who is on my team", []string{"github__get_team_members", "github__get_teams"}},
		{"reply to the comment on my pull request", []string{"github__add_reply_to_pull_request_comment"}},
		{"my website is down, what happened?", []string{"vercel__list_deployments", "vercel__get_runtime_logs", "vercel__get_deployment"}},
		{"why did my last deploy fail", []string{"vercel__ui_get_build_log_excerpt", "vercel__list_deployment_events", "vercel__list_deployments", "vercel__get_deployment"}},
		{"put yesterday's version of the site back", []string{"vercel__request_rollback"}},
		{"is my domain set up correctly", []string{"vercel__get_domain_config", "vercel__get_domain"}},
		{"thanks!", nil},
		{"hello there", nil},
	}
	right := 0
	quiet := 0
	for _, r := range requests {
		hits := x.Search(r.words, 8, nil)
		switch {
		case r.right == nil && len(hits) == 0:
			quiet++
		case r.right == nil:
			t.Errorf("%q should load no tools, got %v", r.words, hits)
		case found(hits, r.right, 8):
			right++
		default:
			t.Logf("  missed %q", r.words)
		}
	}
	tasks := len(requests) - 2
	t.Logf("what people type: %d of %d tasks right in the first 8 (%.0f%%)", right, tasks, 100*float64(right)/float64(tasks))
	if quiet != 2 {
		t.Fatalf("greetings must load nothing")
	}
	if right < 10 {
		t.Fatalf("only %d of %d; the baseline is 10", right, tasks)
	}
}

func TestWordsMeetInAllTheirForms(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"deployments", "deploy"}, {"deploying", "deployed"}, {"updated", "update"}, {"issues", "issue"},
		{"repositories", "repository"}, {"branches", "branch"}, {"pullRequests", "pull requests"},
	} {
		if !slices.Equal(Words(c.a), Words(c.b)) {
			t.Errorf("%q gives %v and %q gives %v; they must match", c.a, Words(c.a), c.b, Words(c.b))
		}
	}
	if got := Words("get_runtime_logs"); !slices.Equal(got, []string{"get", "runtim", "log"}) {
		t.Errorf("get_runtime_logs gives %v", got)
	}
	if got := Words("please can you help me"); len(got) != 0 {
		t.Errorf("polite words must be dropped, got %v", got)
	}
}

func TestSearchKeepsToAllowedTools(t *testing.T) {
	x := Build(savedTools(t))
	onlySupabase := func(name string) bool { return strings.HasPrefix(name, "supabase__") }
	for _, h := range x.Search("create branch", 10, onlySupabase) {
		if !onlySupabase(h.Name) {
			t.Fatalf("got %s, which was not allowed", h.Name)
		}
	}
}

func TestSameToolsShareOneIndex(t *testing.T) {
	docs := savedTools(t)
	a, b := For(docs), For(slices.Clone(docs))
	if a != b {
		t.Fatal("identical tools must share one index")
	}
	changed := slices.Clone(docs)
	changed[0].Description += " changed"
	if For(changed) == a {
		t.Fatal("different tools must get their own index")
	}
}

func TestTopicsSayWhatAServerIsFor(t *testing.T) {
	x := Build(savedTools(t))
	topics := x.Topics("github", 6)
	for _, want := range []string{"issue", "pull", "request"} {
		if !slices.Contains(topics, want) {
			t.Errorf("github topics %v should have %q", topics, want)
		}
	}
	for _, generic := range []string{"get", "list", "create"} {
		if slices.Contains(topics, generic) {
			t.Errorf("github topics %v should not have %q", topics, generic)
		}
	}
}

func TestSearchIsFast(t *testing.T) {
	x := Build(savedTools(t))
	began := time.Now()
	for range 100 {
		x.Search("show me the open pull requests waiting for review", 8, nil)
	}
	if each := time.Since(began) / 100; each > 5*time.Millisecond {
		t.Fatalf("a search took %s; it must stay under 5ms", each)
	}
}

func TestExamplesAreThePlainestReadingTools(t *testing.T) {
	x := Build(savedTools(t))
	examples := x.Examples("github", 5)
	if len(examples) != 5 || !slices.Contains(examples, "github__list_issues") || !slices.Contains(examples, "github__list_pull_requests") {
		t.Fatalf("github examples = %v", examples)
	}
	for _, name := range examples {
		own := strings.TrimPrefix(name, "github__")
		if !strings.HasPrefix(own, "list_") && !strings.HasPrefix(own, "get_") && !strings.HasPrefix(own, "search_") {
			t.Errorf("%s does not only read", name)
		}
	}
	if x.Examples("nobody", 5) != nil {
		t.Error("a group with no tools has no examples")
	}
}
