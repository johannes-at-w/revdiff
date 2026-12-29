package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/umputun/revdiff/app/annotation"
	"github.com/umputun/revdiff/app/fsutil"
)

// Files of a --review folder. The lock is held while the review is open, the status is written last.
const (
	reviewLock    = "rdfx.lock"
	reviewLive    = "live"    // notes of the last O that nobody has read yet
	reviewSent    = "sent"    // notes of the last O that wait printed
	reviewOut     = "out"     // notes of the end of the review
	reviewStatus  = "status"  // exit code, or statusClosed
	reviewError   = "err"     // error text of a failed review
	reviewAnswers = "answers" // directory with the answers rdfx has not read yet
)

const (
	statusClosed      = "closed" // the terminal went away before the user finished
	reviewStartLimit  = 15 * time.Second
	reviewLockLimit   = time.Second
	reviewPoll        = 200 * time.Millisecond
	reviewLeftoverAge = 24 * time.Hour // Claude may collect the last notes long after the review ended
)

// reviewDir is the folder through which a --review session talks to `rdfx wait` and `rdfx answer`.
type reviewDir string

func (d reviewDir) file(name string) string { return filepath.Join(string(d), name) }

// open creates the folder and takes its lock, which the returned file holds until it is closed.
// It also removes the folders next to it that a finished review left because nobody waited for it.
// A folder without a lock that already has files with the names of a review is refused, since they are not of a review.
func (d reviewDir) open() (*os.File, error) {
	if _, err := os.Stat(d.file(reviewLock)); err != nil && len(d.files()) > 0 {
		return nil, fmt.Errorf("%s holds files of something else, use a new folder", d)
	}
	if err := os.MkdirAll(d.file(reviewAnswers), 0o700); err != nil {
		return nil, fmt.Errorf("create review folder: %w", err)
	}
	lock, err := os.OpenFile(d.file(reviewLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create review lock: %w", err)
	}
	// running() in another process holds the lock for a moment
	for started := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if time.Since(started) > reviewLockLimit {
			_ = lock.Close()
			return nil, fmt.Errorf("another review uses %s", d)
		}
	}
	d.clear()
	d.sweep()
	return lock, nil
}

// sweep removes the sibling review folders whose review is over and that did not change for reviewLeftoverAge.
func (d reviewDir) sweep() {
	locks, err := filepath.Glob(filepath.Join(filepath.Dir(filepath.Clean(string(d))), "*", reviewLock))
	if err != nil {
		return
	}
	for _, lock := range locks {
		old := reviewDir(filepath.Dir(lock))
		info, err := os.Stat(string(old))
		if err == nil && time.Since(info.ModTime()) > reviewLeftoverAge && !old.running() {
			old.remove()
		}
	}
}

// running reports whether a live process holds the lock.
func (d reviewDir) running() bool {
	lock, err := os.Open(d.file(reviewLock))
	if err != nil {
		return false
	}
	defer lock.Close()
	return syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

// remove deletes the files of the review, and the folder unless it holds anything else.
func (d reviewDir) remove() {
	d.clear()
	_ = os.Remove(d.file(reviewAnswers))
	_ = os.Remove(d.file(reviewLock))
	_ = os.Remove(string(d))
}

// clear deletes what a review left in the folder, except the lock and the empty answers directory.
func (d reviewDir) clear() {
	for _, path := range d.files() {
		_ = os.Remove(path)
	}
}

// files lists what clear deletes.
func (d reviewDir) files() []string {
	var found []string
	for _, name := range []string{reviewLive, reviewSent, reviewOut, reviewStatus, reviewError} {
		if _, err := os.Lstat(d.file(name)); err == nil {
			found = append(found, d.file(name))
		}
	}
	answers, _ := os.ReadDir(d.file(reviewAnswers))
	for _, e := range answers {
		found = append(found, filepath.Join(d.file(reviewAnswers), e.Name()))
	}
	return found
}

// fail records in the folder an error from before the review started.
func (d reviewDir) fail(failure error) {
	if d == "" {
		return
	}
	if lock, err := d.open(); err == nil {
		d.finish("1", failure)
		_ = lock.Close()
	}
}

// finish records how the review ended; the first call wins.
func (d reviewDir) finish(status string, failure error) {
	if _, err := os.Stat(d.file(reviewStatus)); err == nil {
		return
	}
	if failure != nil {
		_ = os.WriteFile(d.file(reviewError), []byte(failure.Error()+"\n"), 0o600)
	}
	_ = fsutil.AtomicWriteFile(d.file(reviewStatus), []byte(status))
}

// runReview runs the review and records its end in the --review folder, if there is one.
func runReview(opts options) (int, error) {
	if opts.Review == "" {
		return run(opts)
	}
	dir := reviewDir(opts.Review)
	lock, err := dir.open()
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	code, err := run(opts)
	if err != nil {
		dir.finish("1", err)
		return code, err
	}
	dir.finish(strconv.Itoa(code), nil)
	return code, nil
}

// waitReview blocks until the user sends notes with O or ends the review, and prints the notes to out.
// It first reports the notes printed by the previous call that got no answer as noted. The end of the review deletes the folder.
func waitReview(dir reviewDir, out io.Writer) error {
	if sent, err := os.ReadFile(dir.file(reviewSent)); err == nil && dir.running() {
		if err := dir.drop(annotation.Reply{Notes: string(sent)}); err != nil {
			return err
		}
	}
	started, opened := time.Now(), false
	for {
		running := dir.running() // before the status, which the review writes while it still holds the lock
		if status, err := os.ReadFile(dir.file(reviewStatus)); err == nil {
			return dir.printEnd(string(status), out)
		}
		if _, err := os.Stat(dir.file(reviewLive)); err == nil && running {
			return dir.printSent(out)
		}
		opened = opened || running
		if !running {
			// the lock file exists for a moment before its owner holds it
			lock, err := os.Stat(dir.file(reviewLock))
			switch {
			case err == nil && (opened || time.Since(lock.ModTime()) > 2*reviewLockLimit):
				dir.remove()
				return errClosed
			case err != nil && time.Since(started) > reviewStartLimit:
				return fmt.Errorf("no review started in %s", dir)
			}
		}
		time.Sleep(reviewPoll)
	}
}

var errClosed = errors.New("the review was closed before it finished; its notes are in ~/.config/revdiff/history")

// printSent takes the notes before it reads them, so that an O in between is left for the next call.
func (d reviewDir) printSent(out io.Writer) error {
	if err := os.Rename(d.file(reviewLive), d.file(reviewSent)); err != nil {
		return fmt.Errorf("take the sent notes: %w", err)
	}
	content, err := os.ReadFile(d.file(reviewSent))
	if err != nil {
		return fmt.Errorf("read the sent notes: %w", err)
	}
	_, err = fmt.Fprintf(out, `%s
[to answer under a note: %[2]s answer %[3]s '<its ## line>' with the text on stdin]

[sent with O, the review is still open; to keep listening run: %[2]s wait %[3]s]
`, content, os.Args[0], d)
	return err //nolint:wrapcheck // stdout
}

func (d reviewDir) printEnd(status string, out io.Writer) error {
	defer d.remove()
	switch status {
	case "0", strconv.Itoa(exitCodeAnnotations):
		content, err := os.ReadFile(d.file(reviewOut))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read the notes: %w", err)
		}
		_, err = out.Write(content)
		return err //nolint:wrapcheck // stdout
	case strconv.Itoa(exitCodeDiscarded):
		_, err := fmt.Fprintln(out, "[stopped with Q]")
		return err //nolint:wrapcheck // stdout
	case statusClosed:
		return errClosed
	default:
		text, _ := os.ReadFile(d.file(reviewError))
		return fmt.Errorf("the review failed: %s", strings.TrimSpace(string(text)))
	}
}

// answerReview shows the text from in under the note with this "## " line, which must be one of the last O.
func answerReview(dir reviewDir, header string, in io.Reader) error {
	if !dir.running() {
		return fmt.Errorf("no open review in %s; answer in chat", dir)
	}
	sent, err := os.ReadFile(dir.file(reviewSent))
	if err != nil {
		return fmt.Errorf("no notes were sent: %w", err)
	}
	note, ok := findRecord(string(sent), header)
	if !ok {
		return fmt.Errorf("no such note in the last O: %s", header)
	}
	content, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	text := strings.TrimSpace(string(content))
	if text == "" {
		return errors.New("the answer is empty")
	}
	return dir.drop(annotation.Reply{Notes: note, Answer: text})
}

// findRecord returns the record of notes, as FormatOpen writes them, that starts with this "## " line.
func findRecord(notes, header string) (string, bool) {
	records, err := annotation.Parse(strings.NewReader(notes))
	if err != nil {
		return "", false
	}
	for _, a := range records {
		store := annotation.NewStore()
		store.Add(a)
		if record := store.FormatOutput(); strings.HasPrefix(record, header+"\n") {
			return record, true
		}
	}
	return "", false
}

// drop puts a reply into the answers directory, where the review sees it only once it is complete.
func (d reviewDir) drop(reply annotation.Reply) error {
	content, err := json.Marshal(reply)
	if err != nil {
		return fmt.Errorf("encode the answer: %w", err)
	}
	name := strconv.FormatInt(time.Now().UnixNano(), 10)
	tmp := filepath.Join(d.file(reviewAnswers), "."+name)
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(d.file(reviewAnswers), name)); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}

// reviewCommand runs `wait <folder>` and `answer <folder> <## line>`; ok is false for any other arguments.
func reviewCommand(args []string, in io.Reader, out io.Writer) (ok bool, err error) {
	switch {
	case len(args) == 2 && args[0] == "wait":
		return true, waitReview(reviewDir(args[1]), out)
	case len(args) == 3 && args[0] == "answer":
		return true, answerReview(reviewDir(args[1]), args[2], in)
	}
	return false, nil
}
