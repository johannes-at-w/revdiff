package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	assert.JSONEq(t, `{"Notes":"## a.md:3 (+)\nwhy?\n","Answer":"because"}`, string(content))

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
	assert.JSONEq(t, `{"Notes":"## a.md:3 (+)\ndo it\n","Answer":""}`, string(content))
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
			old := time.Now().Add(-time.Minute)
			require.NoError(t, os.Chtimes(dir.file(reviewLock), old, old))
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
		old := time.Now().Add(-25 * time.Hour)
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

func TestWaitReview_StartingReviewIsNotClosed(t *testing.T) {
	dir := reviewDir(filepath.Join(t.TempDir(), "review"))
	require.NoError(t, os.MkdirAll(string(dir), 0o700))
	write(t, dir.file(reviewLock), "") // created, not held yet
	var lock *os.File
	time.AfterFunc(300*time.Millisecond, func() {
		lock, _ = dir.open()
		_ = os.WriteFile(dir.file(reviewLive), []byte("## a.md:3 (+)\nwhy?\n"), 0o600)
	})
	var out bytes.Buffer
	require.NoError(t, waitReview(dir, &out))
	assert.Contains(t, out.String(), "why?")
	require.NoError(t, lock.Close())
}

func TestReviewDir_OpenWaitsForProbe(t *testing.T) {
	dir, lock := openReview(t)
	require.NoError(t, lock.Close())
	probe, err := os.Open(dir.file(reviewLock))
	require.NoError(t, err)
	require.NoError(t, syscall.Flock(int(probe.Fd()), syscall.LOCK_SH))
	time.AfterFunc(100*time.Millisecond, func() { _ = probe.Close() })
	again, err := dir.open()
	require.NoError(t, err)
	require.NoError(t, again.Close())
}

func TestReviewDir_OpenClearsOldReview(t *testing.T) {
	dir, lock := openReview(t)
	for _, name := range []string{reviewLive, reviewSent, reviewOut, reviewStatus, reviewError, "answers/1", "answers/.2"} {
		write(t, dir.file(name), "old")
	}
	require.NoError(t, lock.Close())
	lock, err := dir.open()
	require.NoError(t, err)
	defer lock.Close()
	files, err := filepath.Glob(filepath.Join(string(dir), "*"))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{dir.file(reviewLock), dir.file(reviewAnswers)}, files)
	left, err := os.ReadDir(dir.file(reviewAnswers))
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestWaitReview_EndWinsOverUnreadNotes(t *testing.T) {
	dir, _ := openReview(t)
	write(t, dir.file(reviewLive), "## a.md:3 (+)\nwhy?\n")
	write(t, dir.file(reviewOut), "## a.md:3 (+)\nrename\n")
	dir.finish("10", nil)
	var out bytes.Buffer
	require.NoError(t, waitReview(dir, &out))
	assert.Equal(t, "## a.md:3 (+)\nrename\n", out.String())
}

func TestReviewDir_Fail(t *testing.T) {
	reviewDir("").fail(errors.New("ignored"))
	dir := reviewDir(filepath.Join(t.TempDir(), "review"))
	dir.fail(errors.New("no such theme"))
	require.EqualError(t, waitReview(dir, &bytes.Buffer{}), "the review failed: no such theme")
}

func TestReviewDir_OpenRefusesForeignFiles(t *testing.T) {
	for _, name := range []string{"out", "answers/data.csv"} {
		dir := reviewDir(t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Dir(dir.file(name)), 0o700))
		write(t, dir.file(name), "mine")
		_, err := dir.open()
		require.ErrorContains(t, err, "use a new folder")
		dir.fail(errors.New("bad theme"))
		assert.FileExists(t, dir.file(name))
	}
	dir := reviewDir(t.TempDir())
	write(t, dir.file("in"), "patch")
	lock, err := dir.open()
	require.NoError(t, err, "other names are no problem")
	require.NoError(t, lock.Close())
}
