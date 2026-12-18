// Package helper has the tests of the image's scripts. Each test runs the
// script files themselves, as the agent runs them in a volume's helper.
package helper

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// helper is one volume's helper on this machine: a folder for the copy and
// one for the stamps.
type helper struct {
	t       *testing.T
	scripts string
	stamps  string
	volume  string
}

// newHelper finds the scripts and makes the two folders.
//
// HELPER_SCRIPTS names the folder with the scripts (in the image: /ksv).
// Without it the repository's own are run.
func newHelper(t *testing.T) *helper {
	t.Helper()
	scripts := os.Getenv("HELPER_SCRIPTS")
	if scripts == "" {
		scripts = "scripts"
	}
	scripts, err := filepath.Abs(scripts)
	must(t, err)
	root := t.TempDir()
	h := &helper{
		t:       t,
		scripts: scripts,
		stamps:  filepath.Join(root, "stamps"),
		volume:  filepath.Join(root, "volume"),
	}
	must(t, os.MkdirAll(h.volume, 0700))
	return h
}

// run runs one script and gives what it wrote to its standard output. env is
// added to the script's environment, and stdin is its input.
//
// HELPER_TOOLS names a folder with the tools the image has (busybox's): the
// script then runs under that folder's sh, with those tools only. Without
// it the file is executed by its first line, with the tools of the machine:
// inside the image, the image's own.
func (h *helper) run(name, stdin string, env ...string) (string, error) {
	return h.runOn(h.volume, name, stdin, env...)
}

func (h *helper) runOn(volume, name, stdin string, env ...string) (string, error) {
	file := filepath.Join(h.scripts, name)
	cmd, path := exec.Command(file), os.Getenv("PATH")
	if tools := os.Getenv("HELPER_TOOLS"); tools != "" {
		cmd, path = exec.Command(filepath.Join(tools, "sh"), file), tools
	}
	cmd.Env = append(
		[]string{"PATH=" + path, "KSV_STAMPS=" + h.stamps, "KSV_VOLUME=" + volume},
		env...,
	)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", name, err, stderr.String())
	}
	return string(out), nil
}

// ok runs a script that must end well.
func (h *helper) ok(name string, env ...string) string {
	h.t.Helper()
	out, err := h.run(name, "", env...)
	must(h.t, err)
	return out
}

// look is what a look says, its words on one line.
func (h *helper) look() string {
	h.t.Helper()
	return strings.Join(strings.Fields(h.ok("look")), " ")
}

func (h *helper) path(name string) string { return filepath.Join(h.volume, name) }

func (h *helper) write(name, content string) {
	h.t.Helper()
	must(h.t, os.MkdirAll(filepath.Dir(h.path(name)), 0700))
	must(h.t, os.WriteFile(h.path(name), []byte(content), 0600))
}

func (h *helper) read(name string) string {
	h.t.Helper()
	content, err := os.ReadFile(h.path(name))
	must(h.t, err)
	return string(content)
}

func (h *helper) exists(name string) bool {
	_, err := os.Lstat(h.path(name))
	return err == nil
}

// stamp is one of the stamps' files, as it is.
func (h *helper) stamp(name string) string {
	h.t.Helper()
	content, err := os.ReadFile(filepath.Join(h.stamps, name))
	must(h.t, err)
	return string(content)
}

// noted reports whether a take-in's notes have the path as it is now, by
// its change time and its inode number. The name in the note is not
// compared: busybox's stat and GNU's print a name byte for byte, but the
// stat of a machine that runs these tests with its own tools need not (the
// one of uutils prints U+FFFD for a byte that is no UTF-8). `look` reads
// its walk and the notes from the same stat, so it is right with either.
func (h *helper) noted(name string) bool {
	h.t.Helper()
	info, err := os.Lstat(h.path(name))
	must(h.t, err)
	is := info.Sys().(*syscall.Stat_t)
	note := fmt.Sprintf("\n%d %d /", is.Ctim.Sec, is.Ino)
	return strings.Contains("\n"+h.stamp("taken"), note)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, got, want, what string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

func check(t *testing.T, holds bool, what string) {
	t.Helper()
	if !holds {
		t.Fatal(what)
	}
}

// Change times are in whole seconds: a second between two steps tells them
// apart.
func aSecond() { time.Sleep(1100 * time.Millisecond) }

// The scripts of the watch: a change is told by the change time, also one
// that leaves an old date on the file, and a copy is saved only up to the
// start of a save that was answered.
func TestWatchScripts(t *testing.T) {
	h := newHelper(t)
	h.write("a.txt", "one")
	h.write("sub/b\nc.txt", "two")
	must(t, os.Symlink("nowhere", h.path("link")))
	// Without the two seconds a save notes its start early by, one second
	// between two steps tells them apart.
	margin := "KSV_MARGIN=0"
	save := func() {
		t.Helper()
		h.ok("begin", margin)
		h.ok("done")
	}

	// The copy's file system is told to write what it holds. The image's
	// sync takes a file and syncs its file system; an older busybox's
	// takes none and syncs them all. Neither says anything.
	equal(t, h.ok("flush"), "", "flush")

	// No stamps: the copy counts as changed, and there is nothing to say
	// since when it is saved.
	equal(t, h.look(), "unsaved moving", "a look with no stamps")
	_, err := h.run("since", "")
	check(t, err != nil, "since said something with no stamp")
	// Nothing is marked as saved that no save began for.
	_, err = h.run("done", "")
	check(t, err != nil, "done marked a copy as saved that no save began for")

	// A save begins after the last change, and is answered: the copy is
	// saved, and quiet.
	aSecond()
	h.look()
	equal(t, h.look(), "unsaved", "a quiet copy that is not saved")
	h.ok("begin", margin)
	equal(t, h.look(), "unsaved", "a save that is not answered yet")
	h.ok("done")
	equal(t, h.look(), "", "a saved copy")
	// The stamp is what `since` prints.
	since := strings.TrimSpace(h.ok("since"))
	at, err := strconv.ParseInt(since, 10, 64)
	must(t, err)
	check(t, time.Now().Unix()-at <= 5, "the saved stamp is not the save's start: "+since)
	equal(t, since, strings.TrimSpace(h.stamp("saved")), "since")

	// A file gets an old date: only its change time says that it changed.
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	must(t, os.Chtimes(h.path("a.txt"), old, old))
	equal(t, h.look(), "unsaved moving", "a file with an old date")

	// A save that began before a change does not cover it: here a file
	// that is removed, which only its folder's change time tells.
	aSecond()
	h.ok("begin", margin)
	must(t, os.Remove(h.path("sub/b\nc.txt")))
	h.ok("done")
	check(t, strings.Contains(h.look(), "unsaved"), "a change after the save began is saved")

	// A stamp that is no time: the copy counts as changed.
	aSecond()
	save()
	check(t, !strings.Contains(h.look(), "unsaved"), "a saved copy counts as changed")
	must(t, os.WriteFile(filepath.Join(h.stamps, "saved"), []byte("soon"), 0600))
	check(t, strings.Contains(h.look(), "unsaved"), "a stamp that is no time passes")

	// A walk that reads nothing is a look that failed, not a quiet copy.
	said, err := h.runOn(filepath.Join(h.volume, "gone"), "look", "")
	check(t, err != nil, "a look at no copy ended well")
	equal(t, said, "", "a look at no copy")

	// As a node runs it, a save notes its start two seconds early.
	h.ok("begin")
	began, err := strconv.ParseInt(strings.TrimSpace(h.stamp("saving")), 10, 64)
	must(t, err)
	early := time.Now().Unix() - began
	check(t, early >= 2 && early <= 4, fmt.Sprintf("a save notes its start %d s early", early))
}

// takeIn runs a take-in's scripts as the agent does, after its `begin` and
// `settle`: the three lists, then `bring` in place of restic's restore into
// the staging folder, then `move`.
func (h *helper) takeIn(take, drop []string, bring func(staging string)) error {
	h.t.Helper()
	return h.takeInOnly(take, nil, drop, bring)
}

// list writes one of a take-in's lists as the agent does: one path a line,
// and a NUL byte for a line break in a name.
func (h *helper) list(name string, paths []string) {
	h.t.Helper()
	input := ""
	for _, path := range paths {
		input += strings.ReplaceAll(path, "\n", "\x00") + "\n"
	}
	said, err := h.run("list", input, "KSV_LIST="+name)
	must(h.t, err)
	equal(h.t, said, "2\n", "what list says of how it reads a list")
	equal(h.t, h.stamp(name), input, "the list "+name)
}

// takeInOnly is a take-in for which restic was asked by patterns that other
// names match too: the agent reads what came to the staging folder
// (`staged`), and names all of it that is not in `only` as not to come
// (take.extra). With no `only` it does neither.
func (h *helper) takeInOnly(
	take, only, drop []string,
	bring func(staging string),
) error {
	h.t.Helper()
	h.list("take.patterns", nil)
	h.list("take.paths", take)
	h.list("drop.paths", drop)
	staging := h.path(".ksv/in")
	must(h.t, os.MkdirAll(staging, 0700))
	bring(staging)
	if only != nil {
		var extra []string
		said := h.ok("staged")
		lines, end, ended := strings.Cut(said, "\n.\n")
		check(h.t, ended && end == "", "staged did not end its list with a dot alone")
		for line := range strings.SplitSeq(lines, "\n") {
			path := strings.TrimPrefix(strings.ReplaceAll(line, "\x00", "\n"), ".")
			if !slices.Contains(only, path) {
				extra = append(extra, path)
			}
		}
		h.list("take.extra", extra)
	}
	_, err := h.run("move", "")
	return err
}

// stage writes a file into a take-in's staging folder.
func stage(t *testing.T, staging, name, content string) {
	t.Helper()
	file := filepath.Join(staging, name)
	must(t, os.MkdirAll(filepath.Dir(file), 0700))
	must(t, os.WriteFile(file, []byte(content), 0600))
}

// A take-in: what the other nodes changed comes in, what they removed goes,
// what the app changed since the node's own save began stays, and nothing
// goes through a link.
func TestTakeInScripts(t *testing.T) {
	h := newHelper(t)
	odd := "dir/a [1]*?$HOME name "
	h.write("keep.txt", "old")
	h.write("gone.txt", "old")
	h.write("own.txt", "old")
	h.write("own-gone.txt", "old")
	h.write("dir/a", "a")
	// Folders the other node removed with what was in them: one the app
	// left alone, and one the app makes a file in after the save began.
	h.write("gone-dir/sub/f", "old")
	h.write("kept-dir/old", "old")
	// A file with two names, both of which the other node removed.
	h.write("twin-a", "old")
	must(t, os.Link(h.path("twin-a"), h.path("twin-b")))
	// A file with two names: the other node changed one and removed the
	// other.
	h.write("pair-a", "old")
	must(t, os.Link(h.path("pair-a"), h.path("pair-b")))
	// A link the other node made a file of, and a link of the node's own
	// that the other node removed a file behind.
	h.write("target/keep", "kept")
	must(t, os.Symlink("target", h.path("link")))
	h.write("b/x", "b's")
	must(t, os.Symlink("b", h.path("a")))

	// The node's own save begins, and its second is waited out.
	aSecond()
	h.ok("begin")
	h.ok("settle")
	began, err := strconv.ParseInt(strings.TrimSpace(h.stamp("began")), 10, 64)
	must(t, err)
	check(t, time.Now().Unix() > began, "settle came back within the second the save began in")
	// The app goes on writing while the other nodes' files come.
	h.write("own.txt", "mine")
	h.write("own-gone.txt", "mine")
	h.write("kept-dir/new", "mine")
	// What an earlier take-in left.
	h.write(".ksv/in/stale", "left")
	must(t, os.WriteFile(filepath.Join(h.stamps, "drop.paths"), []byte("/keep.txt\n"), 0600))

	take := []string{
		"/keep.txt", "/own.txt", "/dir/b", "/" + odd, "/.hidden", "/link", "/new/sub/f", "/pair-a",
	}
	drop := []string{
		"/own-gone.txt", "/gone.txt", "/a/x", "/twin-a", "/twin-b", "/pair-b",
		"/gone-dir/sub/f", "/gone-dir/sub", "/gone-dir", "/kept-dir/old", "/kept-dir",
	}
	must(t, h.takeIn(take, drop, func(staging string) {
		check(t, !h.exists(".ksv/in/stale"), "an earlier take-in's files are still staged")
		stage(t, staging, "keep.txt", "theirs")
		stage(t, staging, "own.txt", "theirs")
		stage(t, staging, "dir/b", "b")
		stage(t, staging, odd, "odd")
		stage(t, staging, ".hidden", "hidden")
		stage(t, staging, "link", "a file now")
		stage(t, staging, "new/sub/f", "f")
		stage(t, staging, "pair-a", "theirs")
	}))

	equal(t, h.read("keep.txt"), "theirs", "a file the other node changed")
	equal(t, h.read("dir/a"), "a", "a file nobody changed")
	equal(t, h.read("dir/b"), "b", "a new file in a folder the copy has")
	equal(t, h.read(odd), "odd", "a file with an odd name")
	equal(t, h.read(".hidden"), "hidden", "a file whose name begins with a dot")
	equal(t, h.read("new/sub/f"), "f", "a new folder")
	equal(t, h.read("own.txt"), "mine", "a file the app changed after the save began")
	check(t, !h.exists("gone.txt"), "a file the other node removed is still there")
	equal(t, h.read("own-gone.txt"), "mine", "a removed file the app changed after the save began")
	// A folder goes with what was in it, though each removal in it moved
	// its change time. One the app made a file in stays, with that file.
	check(t, !h.exists("gone-dir"), "a folder the other node removed is still there")
	check(t, !h.exists("kept-dir/old"), "a file the other node removed is still in its folder")
	equal(t, h.read("kept-dir/new"), "mine", "a file the app made in a removed folder")
	// Both names go, though the removal of one moved the other's change time.
	check(t, !h.exists("twin-a") && !h.exists("twin-b"), "a name of a removed file is still there")
	// So does the removed name of a file whose other name was replaced:
	// the replacement moved its change time too.
	equal(t, h.read("pair-a"), "theirs", "the changed name of a file with two names")
	check(t, !h.exists("pair-b"), "the removed name of a file with two names is still there")
	// The link is replaced by the file, and nothing went into its folder.
	is, err := os.Lstat(h.path("link"))
	must(t, err)
	check(t, is.Mode().IsRegular(), "the link was followed, not replaced")
	equal(t, h.read("link"), "a file now", "the file that replaced a link")
	equal(t, h.read("target/keep"), "kept", "the folder the link named")
	check(t, !h.exists("target/link"), "a file went into the folder a link named")
	// Nothing is removed behind the node's own link.
	equal(t, h.read("b/x"), "b's", "a removal went through a link")

	// Nothing of the take-in is left but its notes: the change time of
	// what it moved, and of the folders it moved into.
	check(t, !h.exists(".ksv"), "the staging folder is still there")
	lists := []string{
		"take.patterns", "take.paths", "take.extra", "drop.paths",
		"drop.now", "moved", "moved.dirs",
	}
	for _, name := range lists {
		_, err := os.Stat(filepath.Join(h.stamps, name))
		check(t, errors.Is(err, os.ErrNotExist), "a list is left: "+name)
	}
	for _, name := range []string{"keep.txt", "new/sub/f", "dir", ""} {
		check(t, h.noted(name), "no note of "+filepath.Join(h.volume, name))
	}

	// A file that was to come and is not there fails the take-in.
	err = h.takeIn([]string{"/missing"}, nil, func(string) {})
	check(t, err != nil && strings.Contains(err.Error(), "did not come: /missing"),
		fmt.Sprintf("a file that did not come: %v", err))
	// So does one that restic did not bring though the copy has a file of
	// that name, and then nothing has moved and nothing is removed.
	err = h.takeIn([]string{"/keep.txt", "/dir/c"}, []string{"/dir/a"}, func(staging string) {
		stage(t, staging, "dir/c", "c")
	})
	check(t, err != nil && strings.Contains(err.Error(), "did not come: /keep.txt"),
		fmt.Sprintf("a file of the copy that did not come: %v", err))
	check(t, !h.exists("dir/c"), "a file moved though another did not come")
	equal(t, h.read("dir/a"), "a", "a file was removed though one did not come")
	// So does a take-in with no stamp of the node's own save.
	must(t, os.Remove(filepath.Join(h.stamps, "began")))
	check(t, h.takeIn(nil, nil, func(string) {}) != nil, "a take-in with no save of the node's own")
	_, err = h.run("settle", "")
	check(t, err != nil, "settle waited for a save that did not begin")
}

// A name can have a line break in it, or bytes that are no UTF-8. Such a
// file comes, goes and is noted as any other. restic brings what only looks
// like a name with a line break to the staging folder too: that is removed
// there, and what the copy has of that name stays as it is.
func TestTakeInOfANameWithAnyByte(t *testing.T) {
	h := newHelper(t)
	broken, latin, inner, ends := "line\nbreak", "caf\xe9", "d\nx/in\n\xff", "cr\rlf\r"
	// Names whose second line begins as a time far ahead: one that stays,
	// one that comes.
	ahead, asNote := "a\n9999999999 z", "b\n9999999999 5 x"
	h.write(ahead, "old")
	h.write(broken, "old")
	h.write("sub/odd-name", "mine")
	h.write("line-break", "mine")
	// Each is the first line of a name the other node removed.
	h.write("gone", "mine")
	h.write("gone\nfile", "old")
	h.write("away\xfe", "old")
	aSecond()
	h.look()
	h.ok("begin", "KSV_MARGIN=0")
	h.ok("settle")

	take := []string{
		"/" + broken, "/" + latin, "/d\nx", "/" + inner, "/" + ends, "/sub/odd\nname",
		"/" + asNote,
	}
	keep := append([]string{"/sub"}, take...)
	drop := []string{"/gone\nfile", "/away\xfe"}
	must(t, h.takeInOnly(take, keep, drop, func(staging string) {
		for _, path := range take {
			if path != "/d\nx" {
				stage(t, staging, path, "theirs")
			}
		}
		stage(t, staging, "line-break", "theirs")
		stage(t, staging, "d-x/in-\xff", "theirs")
		stage(t, staging, "sub/odd-name", "theirs")
	}))
	for _, name := range []string{broken, latin, inner, ends, "sub/odd\nname", asNote} {
		equal(t, h.read(name), "theirs", fmt.Sprintf("the file %q", name))
		check(t, h.noted(name), fmt.Sprintf("no note of %q", name))
	}
	equal(t, h.read("line-break"), "mine", "a file whose name looks like one that came")
	equal(t, h.read("sub/odd-name"), "mine", "a file whose name looks like one that came")
	check(t, !h.exists("d-x"), "a folder whose name looks like one that came is there")
	check(t, !h.exists("gone\nfile") && !h.exists("away\xfe"), "a removed file is still there")
	equal(t, h.read("gone"), "mine", "the file named as the first line of a removed name")

	// What came is no change of the app's, and no line of a name is a time.
	// A file that came and has another name now is a change, also within
	// the second it came in; so is one the app writes.
	h.ok("done")
	equal(t, h.look(), "", "what a look says after a take-in")
	must(t, os.Rename(h.path(latin), h.path("renamed")))
	check(t, strings.Contains(h.look(), "unsaved"), "another name for a file that came is not seen")
	must(t, os.Rename(h.path("renamed"), h.path(latin)))
	aSecond()
	h.write(inner, "the app's")
	check(t, strings.Contains(h.look(), "unsaved"), "a change of a file that came is not seen")
	// The save that passes the notes ends them all.
	aSecond()
	h.ok("begin", "KSV_MARGIN=0")
	h.ok("done")
	equal(t, h.stamp("taken"), "", "the notes after a later save")

	err := h.takeIn([]string{"/not\nthere"}, nil, func(string) {})
	check(t, err != nil && strings.Contains(err.Error(), "did not come: /not\nthere"),
		fmt.Sprintf("a file that did not come: %v", err))
}

// step runs one step of move with paths as its arguments, as move itself
// does through xargs, and gives what the step printed.
func (h *helper) step(args ...string) string {
	h.t.Helper()
	file := filepath.Join(h.scripts, "move")
	cmd, path := exec.Command(file, args...), os.Getenv("PATH")
	if tools := os.Getenv("HELPER_TOOLS"); tools != "" {
		cmd = exec.Command(filepath.Join(tools, "sh"), append([]string{file}, args...)...)
		path = tools
	}
	cmd.Env = []string{"PATH=" + path, "KSV_STAMPS=" + h.stamps, "KSV_VOLUME=" + h.volume}
	out, err := cmd.Output()
	must(h.t, err)
	return string(out)
}

// A file with more than one name is asked about before the first path
// comes or goes, and removed later without a second question. When the
// app has put another file in its place by then, that one is the app's
// own, and stays.
func TestMoveAsksAgainAboutAFileThatIsAnotherNow(t *testing.T) {
	h := newHelper(t)
	for _, name := range []string{"same", "other"} {
		h.write(name, "old")
		must(t, os.Link(h.path(name), h.path(name+"-twin")))
	}
	aSecond()
	h.ok("begin")
	h.ok("settle")
	asked := h.step("ask", "/same", "/other")
	paths := strings.Split(strings.TrimSuffix(asked, "\x00"), "\x00")
	check(t, len(paths) == 2 && strings.HasPrefix(paths[0], "h") && strings.HasPrefix(paths[1], "h"),
		fmt.Sprintf("what was asked about two files with two names: %q", asked))
	// The app saves one of them anew, as many do: a file beside it, moved
	// into its place.
	h.write("other.new", "the app's")
	must(t, os.Rename(h.path("other.new"), h.path("other")))
	h.step(append([]string{"drop"}, paths...)...)
	check(t, !h.exists("same"), "a file with two names that the other node removed is there")
	equal(t, h.read("other"), "the app's", "a file the app put in a removed file's place")
}

// The app can write the staging folder too. A name with line breaks in it
// that reads as options of find is a name and no more: the file comes as
// any other, and nothing is run.
func TestMoveRunsNothingANameSays(t *testing.T) {
	h := newHelper(t)
	h.write("x", "old")
	h.write("d\n/kept", "")
	aSecond()
	h.ok("begin")
	h.ok("settle")
	ran := h.stamps + ".ran"
	name := "x\n-exec\nsh\n-c\n: > \"$KSV_STAMPS.ran\"\n;"
	must(t, h.takeIn(nil, nil, func(staging string) {
		stage(t, staging, name, "")
		stage(t, staging, "d\n/tmp", "")
	}))
	_, err := os.Stat(ran)
	check(t, os.IsNotExist(err), "move ran what a file's name said")
	check(t, h.exists(name) && h.exists("d\n/tmp"), "a file with line breaks in its name")
	check(t, h.noted(name) && h.noted("d\n/tmp"), "no note of such a file")
}

// A link in the staging folder's place would bring files from outside the
// copy: the take-in fails, and nothing comes.
func TestMoveRefusesALinkedStagingFolder(t *testing.T) {
	h := newHelper(t)
	h.ok("begin")
	h.ok("settle")
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "theirs"), nil, 0600))
	err := h.takeIn(nil, nil, func(staging string) {
		must(t, os.Remove(staging))
		must(t, os.Symlink(outside, staging))
	})
	check(t, err != nil, "a take-in through a link in the staging folder's place")
	check(t, !h.exists("theirs"), "a file from outside the copy came in")
}

// What a take-in moved in is no change of the app's: a look does not count
// it, or every node would answer every save with a save. A change after
// that is one. A note ends with the save that passes it.
func TestATakeInIsNoChangeOfTheApps(t *testing.T) {
	h := newHelper(t)
	h.write("a.txt", "one")
	h.write("sub/b.txt", "old")
	aSecond()
	h.look()
	h.ok("begin", "KSV_MARGIN=0")
	h.ok("settle")
	// A note of an earlier take-in, from long before this save, and a line
	// that is no note.
	old := "1000 7 " + h.path("long-ago") + "//\n" + "1000 " + h.path("long-ago") + "\n"
	must(t, os.WriteFile(filepath.Join(h.stamps, "taken"), []byte(old), 0600))
	must(t, h.takeIn([]string{"/sub/b.txt", "/new/c.txt"}, []string{"/a.txt"},
		func(staging string) {
			stage(t, staging, "sub/b.txt", "theirs")
			stage(t, staging, "new/c.txt", "theirs")
		}))
	// The copy is as the current save has it: the node marks it as saved,
	// up to when its own save began.
	h.ok("done")
	check(t, !strings.Contains(h.look(), "unsaved"), "a take-in looks like a change of the app's")
	notes := h.stamp("taken")
	check(t, !strings.Contains(notes, "long-ago"), "a note outlives the save that passed it")
	check(t, h.noted("sub/b.txt"), "the take-in's note is gone")

	// The notes are what keeps the look quiet: without them the files that
	// came count.
	must(t, os.Rename(filepath.Join(h.stamps, "taken"), filepath.Join(h.stamps, "kept")))
	check(t, strings.Contains(h.look(), "unsaved"), "the files that came have no new change time")
	must(t, os.Rename(filepath.Join(h.stamps, "kept"), filepath.Join(h.stamps, "taken")))
	check(t, !strings.Contains(h.look(), "unsaved"), "the notes do not keep the look quiet")

	// The app changes a file that came: its change time is no longer the
	// noted one.
	aSecond()
	h.write("sub/b.txt", "the app's")
	check(t, strings.Contains(h.look(), "unsaved"), "a change of a file that came is not seen")
}
