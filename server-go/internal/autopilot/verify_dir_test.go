package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerVerifiesWorktreeProject(t *testing.T) {
	for _, tc := range []struct {
		name, project, cwd string
		missing            bool
	}{
		{"nested project", "client apps/qipage", "", false},
		{"explicit verify cwd", "client apps/qipage", "suite", false},
		{"repository root", "", "", false},
		{"missing project", "client apps/qipage", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo := initTestRepo(t)
			project := filepath.Join(repo, tc.project)
			writeManifest := func(dir, body string) {
				t.Helper()
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			writeManifest(filepath.Join(project, tc.cwd), `{"name":"original"}`)
			if _, err := gitRun(ctx, repo, "add", "."); err != nil {
				t.Fatal(err)
			}
			if _, err := gitRun(ctx, repo, "commit", "-m", "add project"); err != nil {
				t.Fatal(err)
			}

			mgr := NewManager(t.TempDir(), &fakeRunner{repo: repo}, nil)
			_, err := mgr.StartRun(ctx, StartInput{
				BoardID: "b", CardID: "c", RepoRoot: project,
				Verify: VerifySpec{Command: "git rev-parse --show-prefix && git grep -h . -- package.json", Cwd: tc.cwd},
			})
			if err != nil {
				t.Fatal(err)
			}
			mgr.Wait()
			detail, err := mgr.GetRun("c", "", 1)
			if err != nil || detail == nil || detail.Run.Tracks[0].WorktreePath == "" {
				t.Fatalf("provision track: %+v, %v", detail, err)
			}
			wt := detail.Run.Tracks[0].WorktreePath
			if tc.missing {
				if err := os.Rename(filepath.Join(wt, tc.project), filepath.Join(wt, "moved")); err != nil {
					t.Fatal(err)
				}
				// A successful command here would silently accept the wrong project.
				writeManifest(wt, `{"name":"wrong-root"}`)
			} else {
				writeManifest(filepath.Join(wt, tc.project, tc.cwd), `{"name":"track"}`)
			}

			att, err := mgr.CheckNow(ctx, "c", "t1", "", "")
			if err != nil || att == nil || att.ArchiveRef == "" {
				t.Fatalf("checkpoint: %+v, %v", att, err)
			}
			if tc.missing {
				if att.Status != "crash" || !strings.Contains(att.Reason, "qipage") {
					t.Fatalf("expected missing project to prevent launch: %+v", att)
				}
				return
			}
			want := `{"name":"track"}`
			if tc.project != "" {
				want = filepath.ToSlash(filepath.Join(tc.project, tc.cwd)) + "/\n" + want
			}
			if att.Status != "kept" || att.LogTail != want {
				t.Fatalf("want kept with %q, got %+v", want, att)
			}
		})
	}
}

func TestResolveTrackProjectDir(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wt, err := CreateTrackWorktree(ctx, repo, filepath.Join(t.TempDir(), "track"), "track", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(repo, "app")
	selected := filepath.Join(wt, "app")
	other := filepath.Join(wt, "other")
	for _, dir := range []string{project, selected, other} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{project, selected} {
		if got, err := resolveTrackProjectDir(ctx, project, dir); err != nil || got != dir {
			t.Errorf("expected to keep selected folder %q, got %q, %v", dir, got, err)
		}
	}
	if got, err := resolveTrackProjectDir(ctx, project, other); err == nil {
		t.Errorf("accepted a different track project: %q", got)
	}
	if got, err := resolveTrackProjectDir(ctx, filepath.Join(repo, "gone"), wt); err == nil {
		t.Errorf("used %q after losing the original project", got)
	}
	t.Run("project replaced by link to original", func(t *testing.T) {
		if err := os.Remove(selected); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(project, selected); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if got, err := resolveTrackProjectDir(ctx, project, wt); err == nil {
			t.Errorf("followed a replacement link to the original: %q", got)
		}
	})
}
