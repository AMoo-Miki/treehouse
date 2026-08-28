package main_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const requiredCheckContext = "PR must be raised via no-mistakes"

func stringMap(value any) (map[string]any, error) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, nil
	case map[any]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[fmt.Sprint(key)] = item
		}
		return result, nil
	default:
		return nil, fmt.Errorf("got %T, want map", value)
	}
}

func workflowTrigger(data []byte) (map[string]any, error) {
	var raw map[any]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	for _, key := range []any{"on", true} {
		if value, ok := raw[key]; ok {
			return stringMap(value)
		}
	}
	return nil, fmt.Errorf("workflow has no on trigger")
}

func workflowJobNames(data []byte) ([]string, error) {
	var workflow struct {
		Jobs map[string]struct {
			Name string `yaml:"name"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(workflow.Jobs))
	for _, job := range workflow.Jobs {
		if job.Name != "" {
			names = append(names, job.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func TestRequiredCheckWorkflowHasNoPathFilter(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}

	matches := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yml") {
			continue
		}
		path := filepath.Join(".github", "workflows", entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		names, err := workflowJobNames(data)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if !contains(names, requiredCheckContext) {
			continue
		}
		matches++
		trigger, err := workflowTrigger(data)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		rawPullRequest, ok := trigger["pull_request"]
		if !ok {
			t.Fatalf("%s publishes the required check without a pull_request trigger", path)
		}
		pullRequest, err := stringMap(rawPullRequest)
		if err != nil {
			t.Fatalf("%s pull_request: %v", path, err)
		}
		if _, ok := pullRequest["paths"]; ok {
			t.Errorf("%s required check must not use paths", path)
		}
		if _, ok := pullRequest["paths-ignore"]; ok {
			t.Errorf("%s required check must not use paths-ignore", path)
		}
	}
	if matches != 1 {
		t.Fatalf("required check workflow count = %d, want 1", matches)
	}
}

func TestReleaseWorkflowIsDirectAndPRFree(t *testing.T) {
	path := filepath.Join(".github", "workflows", "release.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	trigger, err := workflowTrigger(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := trigger["workflow_run"]; !ok {
		t.Fatal("release workflow must wait for CI through workflow_run")
	}
	if _, ok := trigger["workflow_dispatch"]; !ok {
		t.Fatal("release workflow must support manual repair")
	}
	if _, ok := trigger["pull_request"]; ok {
		t.Fatal("release workflow must not depend on a pull request")
	}

	text := string(data)
	for _, forbidden := range []string{
		"release-please",
		"pull-requests: write",
		"release-pr-gate-status",
	} {
		if strings.Contains(text, forbidden) {
			t.Errorf("release workflow contains obsolete PR release machinery %q", forbidden)
		}
	}
	for _, required := range []string{
		"next_release.py",
		"github.ref == 'refs/heads/main'",
		"github.event.workflow_run.head_sha == github.sha",
		"workflow_run.conclusion == 'success'",
		"gh release create",
		"--clobber",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("release workflow is missing %q", required)
		}
	}
}

func TestReleasePleaseFilesAreRemoved(t *testing.T) {
	for _, path := range []string{
		".release-please-manifest.json",
		"release-please-config.json",
		".github/scripts/no-mistakes-gate.sh",
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s still exists or could not be checked: %v", path, err)
		}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
