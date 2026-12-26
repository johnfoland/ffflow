//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestInterfaceOutputOptions(t *testing.T) {
	fakeTools(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	touch(t, filepath.Join(home, "x/old_yoyo.mp4"), filepath.Join(root, "work/clip.mp4"),
		filepath.Join(root, "work/old.mov"), filepath.Join(root, "work/old_yoyo.mp4"))
	t.Chdir(filepath.Join(root, "work"))

	d := drive(t)
	d.resize(1000, 24)
	d.choose("yoyo")
	d.pick("clip.mp4")
	d.pick("old.mov")
	d.preview()
	d.sameAsDryRun("yoyo")
	d.waitFor("1 to write and 1 to skip")

	// Overwriting is said, for the output that exists.
	d.press("esc")
	d.change("Existing outputs", "overwrite")
	d.press("enter")
	d.sameAsDryRun("yoyo", "--overwrite")
	d.waitFor("Overwriting is on: 1 file that already exists will be replaced.")
	d.waitFor("old_yoyo.mp4 from old.mov, replacing the one there")

	// A folder, which is asked for when it isn't given.
	d.press("esc")
	d.change("Results go", "to a folder")
	d.press("enter")
	d.waitFor("Type the folder")
	d.waitFor("> Output folder")
	d.typeText("new/out")
	d.press("enter")
	d.sameAsDryRun("yoyo", "--overwrite", "--output-dir", "new/out")
	d.press("esc", "ctrl+u")
	d.typeText("~/x")
	d.press("enter")
	d.sameAsDryRun("yoyo", "--overwrite", "--output-dir", home+"/x")
	d.waitFor("1 file that already exists")

	// A file, for two inputs and of the wrong type.
	d.press("esc")
	d.change("Results go", "to one file")
	d.press("enter")
	d.waitFor("Type the name")
	d.typeText("film.mov")
	d.press("enter")
	d.waitFor("must be a file of type .mp4")
	d.press("esc", "backspace", "backspace", "backspace")
	d.typeText("mp4")
	d.press("enter")
	d.waitFor("for one input file only")
	d.press("esc", "esc")
	d.pick("old.mov")
	d.preview()
	d.sameAsDryRun("yoyo", "--overwrite", "--output", "film.mp4")

	// The folder typed before is still there.
	d.press("esc")
	d.change("Results go", "to a folder")
	d.waitFor("~/x")
	d.press("q")
	if d.option("Output folder"); d.quit {
		t.Error("a letter quits")
	}
	d.press("ctrl+c")
	d.waitQuit()
}

func TestInterfaceTextField(t *testing.T) {
	t.Chdir(t.TempDir())
	touch(t, "clip.mp4")
	d := drive(t)
	d.choose("mute")
	d.pick("clip.mp4")
	d.press("o")
	d.change("Results go", "to a folder")
	d.option("Output folder")
	field := &d.m.options.folder
	is := func(want string) {
		t.Helper()
		if field.text != want || d.m.step != stepOptions || d.quit {
			t.Fatalf("the text is %q, want %q:\n%s", field.text, want, d.screen())
		}
	}

	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ é?/~"
	d.typeText(letters)
	is(letters)
	d.waitFor(letters)
	d.press("ctrl+u")
	d.paste("a line\r\nand \x1b[2J\x1b]0;title\amore\n")
	is("a lineand more")

	// Moving and deleting go by what looks like one character.
	d.press("ctrl+u")
	d.paste("ae\u0301映👩‍👩‍👧z")
	d.press("left", "backspace")
	is("ae\u0301映z")
	d.press("left", "left", "left", "left", "right", "right", "backspace")
	is("a映z")
	d.typeText("é")
	d.press("end", "right")
	d.typeText("!")
	is("aé映z!")
	d.press("home", "left", "backspace")
	d.typeText("~/")
	is("~/aé映z!")

	// The cursor stays visible in a text that is too long.
	for range 30 {
		d.paste("映long ")
	}
	d.paste("end")
	d.waitFor("end")
	d.press("home")
	d.waitFor("映long")
	for _, size := range [][2]int{{40, 12}, {20, 8}, {5, 3}, {1, 1}, {80, 24}} {
		d.resize(size[0], size[1])
		d.press("end", "left", "home", "right", "up", "down")
	}
	d.press("ctrl+c")
	d.waitQuit()
}

// Overwriting is on for one batch only.
func TestInterfaceOverwrites(t *testing.T) {
	clipFolder(t)
	const mine = "mine"
	write := func() {
		t.Helper()
		if err := os.WriteFile("clip_mute.mp4", []byte(mine), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	isMine := func() bool {
		t.Helper()
		content, err := os.ReadFile("clip_mute.mp4")
		if err != nil {
			t.Fatal(err)
		}
		return string(content) == mine
	}
	write()
	before := files(t)

	d := drive(t)
	run := func(overwrite bool) {
		t.Helper()
		d.choose("mute")
		d.pick("clip.mp4")
		d.press("o")
		if overwrite {
			d.change("Existing outputs", "overwrite")
		}
		d.press("enter")
		d.waitFor("to write and")
		d.press("enter")
		d.waitFor("results")
	}
	run(false)
	if d.waitFor("Skipped, already there (1)"); !isMine() {
		t.Error("the output was replaced without asking for it")
	}
	d.press("a")
	run(true)
	if d.waitFor("Written (1)"); isMine() {
		t.Error("the output was not replaced")
	}
	write()
	d.press("a")
	run(false)
	if d.waitFor("Skipped, already there (1)"); !isMine() {
		t.Error("overwriting was still on for the next batch")
	}
	if got := files(t); !slices.Equal(got, before) {
		t.Errorf("the files are %q, were %q", got, before)
	}
}

func TestInterfaceCover(t *testing.T) {
	mediaFolder(t)
	for i := range 40 {
		touch(t, fmt.Sprintf("art/%02d.mp3", i), fmt.Sprintf("art/%02d.txt", i))
	}
	if err := os.Rename("art.png", "art/square.PNG"); err != nil {
		t.Fatal(err)
	}
	touch(t, "art/scan", "art/.hidden.png")
	if err := os.WriteFile("fake.png", []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := drive(t)
	d.choose("cover")
	if shows(d.screen(), "fake.png") {
		t.Errorf("an image is offered as an input:\n%s", d.screen())
	}
	d.pick("a.mp3")
	d.pick("album/")
	d.preview()
	d.waitFor("An image is needed")

	// Every file is offered, the images first. Leaving picks nothing.
	d.press("space")
	d.open("art/")
	d.waitFor("> square.PNG")
	d.goTo("scan")
	d.goTo(".hidden.png")
	d.goTo("39.txt")
	d.press("tab", "esc")
	d.waitFor("none yet")

	// One that is gone when the batch is checked.
	d.press("space")
	d.goTo("scan")
	d.press("space")
	if err := os.Remove("art/scan"); err != nil {
		t.Fatal(err)
	}
	d.press("enter")
	d.waitFor("can't use the image")
	d.waitFor("no such file")

	// One that FFmpeg can't read.
	d.press("esc", "space")
	d.settle()
	d.press("left")
	d.goTo("fake.png")
	d.press("enter")
	d.waitFor("Image fake.png")
	d.press("enter")
	d.waitFor("The image is fake.png.")
	d.press("enter")
	d.waitFor("Failed (2):")
	d.waitFor("Invalid data found")

	// Only the image has to be picked again.
	d.press("esc")
	d.settle()
	d.press("o", "space")
	d.settle()
	d.open("art/")
	d.press("enter")
	d.waitFor("Image art/square.PNG")
	d.press("enter")
	d.sameAsDryRun("cover", "--image", "art/square.PNG")
	d.press("enter")
	d.waitFor("Written (2):\n  a.mp4\n  album/b.mp4\n")

	// The next batch has no image yet.
	d.press("a")
	d.choose("cover")
	d.pick("a.mp3")
	d.preview()
	d.waitFor("An image is needed")
}
