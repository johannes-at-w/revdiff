package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/revdiff/app/annotation"
)

func openReview(t *testing.T) (reviewDir, *os.File) {
	t.Helper()
	dir := reviewDir(filepath.Join(t.TempDir(), "review"))
	lock, err := dir.open()
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	return dir, lock
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestReviewDir_Conversation(t *testing.T) {
	dir, _ := openReview(t)
	_, err := dir.open()
	require.Error(t, err, "one review per folder")

	const header = "## a.md:3 (+)"
	time.AfterFunc(300*time.Millisecond, func() { _ = os.WriteFile(dir.file(reviewLive), []byte(header+"\nwhy?\n"), 0o600) })
	var out bytes.Buffer
	require.NoError(t, waitReview(dir, &out))
	assert.Contains(t, out.String(), header+"\nwhy?\n\n[to answer under a note: ")
	assert.Contains(t, out.String(), " wait "+string(dir)+"]\n")

	require.Error(t, answerReview(dir, "## a.md:4 (+)", strings.NewReader("x")))
	require.Error(t, answerReview(dir, header, strings.NewReader(" \n")))
	require.NoError(t, answerReview(dir, header, strings.NewReader("because\n")))
	files, err := os.ReadDir(dir.file(reviewAnswers))
	require.NoError(t, err)
	require.Len(t, files, 1)
	content, err := os.ReadFile(filepath.Join(dir.file(reviewAnswers), files[0].Name()))
	require.NoError(t, err)
	assert.Equal(t, header+"\nbecause\n", string(content))

	write(t, dir.file(reviewOut), "final\n")
	dir.finish("0", nil)
	out.Reset()
	require.NoError(t, waitReview(dir, &out))
	assert.Equal(t, "final\n", out.String())
	assert.NoDirExists(t, string(dir))
}

func TestWaitReview_ReportsReadNotes(t *testing.T) {
	dir, _ := openReview(t)
	write(t, dir.file(reviewSent), "## a.md:3 (+)\ndo it\n")
	write(t, dir.file(reviewLive), "## a.md:5 (+)\nnext\n")
	require.NoError(t, waitReview(dir, &bytes.Buffer{}))
	files, err := os.ReadDir(dir.file(reviewAnswers))
	require.NoError(t, err)
	require.Len(t, files, 1)
	content, err := os.ReadFile(filepath.Join(dir.file(reviewAnswers), files[0].Name()))
	require.NoError(t, err)
	assert.Equal(t, annotation.NotedHeader+"\n## a.md:3 (+)\ndo it\n", string(content))
}

func TestWaitReview_End(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		failure      error
		out, wantErr string
	}{
		{name: "clean", status: "0"},
		{name: "exit code on annotations", status: "10", out: "note\n"},
		{name: "stopped", status: "30", out: "[stopped with Q]\n"},
		{name: "failed", status: "1", failure: errors.New("bad ref"), wantErr: "the review failed: bad ref"},
		{name: "signaled", status: statusClosed, wantErr: errClosed.Error()},
		{name: "killed", wantErr: errClosed.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, lock := openReview(t)
			if tc.status == "10" {
				write(t, dir.file(reviewOut), "note\n")
			}
			if tc.status != "" {
				dir.finish(tc.status, tc.failure)
				dir.finish("0", nil)
			}
			require.NoError(t, lock.Close())
			var out bytes.Buffer
			err := waitReview(dir, &out)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.wantErr)
			}
			assert.Equal(t, tc.out, out.String())
			assert.NoDirExists(t, string(dir))
			require.Error(t, answerReview(dir, "## a.md:3 (+)", strings.NewReader("x")))
		})
	}
}

func TestReviewDir_SweepAndRemove(t *testing.T) {
	root := t.TempDir()
	age := func(dir reviewDir) {
		old := time.Now().Add(-time.Hour)
		require.NoError(t, os.Chtimes(string(dir), old, old))
	}
	make := func(name string) (reviewDir, *os.File) {
		dir := reviewDir(filepath.Join(root, name))
		lock, err := dir.open()
		require.NoError(t, err)
		return dir, lock
	}
	open, openLock := make("open")
	defer openLock.Close()
	done, doneLock := make("done")
	require.NoError(t, doneLock.Close())
	fresh, freshLock := make("fresh")
	require.NoError(t, freshLock.Close())
	shared, sharedLock := make("shared")
	require.NoError(t, sharedLock.Close())
	write(t, shared.file("mine.txt"), "keep")
	unrelated := filepath.Join(root, "unrelated")
	require.NoError(t, os.Mkdir(unrelated, 0o700))
	age(open)
	age(done)
	age(shared)
	age(reviewDir(unrelated))

	_, lock := make("new")
	defer lock.Close()
	assert.NoDirExists(t, string(done))
	assert.DirExists(t, string(open))
	assert.DirExists(t, string(fresh))
	assert.FileExists(t, shared.file("mine.txt"))
	assert.NoFileExists(t, shared.file(reviewLock))
	assert.DirExists(t, unrelated)
}

func TestReviewCommand(t *testing.T) {
	for _, args := range [][]string{{}, {"wait"}, {"HEAD~1", "HEAD"}, {"answer", "x"}, {"--only=wait", "x"}} {
		ok, err := reviewCommand(args, nil, nil)
		assert.False(t, ok, args)
		assert.NoError(t, err)
	}
	ok, err := reviewCommand([]string{"answer", t.TempDir(), "## a.md:3 (+)"}, strings.NewReader("x"), nil)
	assert.True(t, ok)
	assert.ErrorContains(t, err, "no open review")
}
