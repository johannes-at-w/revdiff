# rdfx

A personal fork of [revdiff](https://github.com/umputun/revdiff), kept as a few commits on top of a release tag. Branch: `master`.

## What differs

- Markdown files open rendered. `M` switches to the source. Each source line is rendered on its own, so annotations keep their source line. A bar marks the level of a heading: `█` 1, `▌` 2, `▎` 3. A thin pale `│` marks a quote.
- `Q` (discard and quit) exits with 30 instead of 0. `q` is unchanged.
- `--review=<folder>` lets another program talk to the open review. Use a new folder for each review:
  - `rdfx wait <folder>` blocks until `O` or the end of the review and prints the notes. The end deletes the folder.
  - `rdfx answer <folder> '<## line>'` puts the text on stdin under the note with that header line.
  - A sent note shows `🦆 …` until its answer comes, or `🦆 noted` once `rdfx wait` runs again without one.
  - A new review deletes the finished review folders next to its own that nobody waited for within a day.
- Shift+Enter or Ctrl+Enter while typing a note saves it and sends the notes like `O`.
- Notes are threads. `Enter` on an answered note writes a reply. An answer of more than three rows folds once a message follows it, and `.` or a click on its last row opens it.
- `O` and `q` output only the notes whose last message is the user's. A note with answers has its messages tagged `[you]` and `[claude]`. The history keeps every thread.
- One new dependency, `github.com/yuin/goldmark/v2`, pinned and vendored.

The rendered view joins no paragraphs that the source splits over several lines, and shows no word-level changes. Files over 1 MB, or with a line of more than 200 pipes, open as source. The outer borders of a table show only while wrap is on (`w`).

## Build

```sh
GOPROXY=off go build -mod=vendor -ldflags "-X main.revision=rdfx-$(git describe --tags) -s -w" -o ~/.local/bin/rdfx ./app/revdiff
```

## Move to a new revdiff release

```sh
git fetch upstream --tags
git rebase --onto <new tag> <old tag> master
git diff <old tag> <new tag> --stat -- vendor   # upstream's own dependency changes
go mod vendor && go test ./...
```

Expect conflicts in `app/ui/diffview.go`. Push with `--force-with-lease`, and never push tags: a `v*` tag starts the release workflow.

Update goldmark only on purpose: pick a release that has been out for some weeks, run `go get github.com/yuin/goldmark/v2@<version> && go mod vendor`, and read the diff of `vendor/github.com/yuin`.
