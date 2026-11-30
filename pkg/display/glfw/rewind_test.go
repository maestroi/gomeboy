//go:build !android

package glfw

import (
	"errors"
	"strings"
	"testing"
)

type rewindTestController struct {
	paused       bool
	enabled      bool
	depth        int
	ensureErr    error
	rewindCalls  int
	lastRewindN  int
	rewindErr    error
	frame        []byte
}

func (c *rewindTestController) LoadROM(string) error { return nil }
func (c *rewindTestController) Pause()               { c.paused = true }
func (c *rewindTestController) Resume()              { c.paused = false }
func (c *rewindTestController) Paused() bool         { return c.paused }
func (c *rewindTestController) Initialised() bool    { return true }
func (c *rewindTestController) QuickSave() error     { return nil }
func (c *rewindTestController) QuickLoad() error     { return nil }
func (c *rewindTestController) SetSpeed(int)         {}
func (c *rewindTestController) Speed() int           { return 1 }

func (c *rewindTestController) RewindEnabled() bool { return c.enabled }
func (c *rewindTestController) EnsureRewind() error {
	if c.ensureErr != nil {
		return c.ensureErr
	}
	c.enabled = true
	if c.depth == 0 {
		c.depth = 1
	}
	return nil
}
func (c *rewindTestController) RewindFrames(n int) error {
	c.rewindCalls++
	c.lastRewindN = n
	if c.rewindErr != nil {
		return c.rewindErr
	}
	if c.depth > 1 {
		c.depth--
	}
	return nil
}
func (c *rewindTestController) RewindDepth() int { return c.depth }
func (c *rewindTestController) FrameRGB() []byte { return c.frame }

func TestBeginEndRewindOwnsPause(t *testing.T) {
	g := &glfwDriver{}
	c := &rewindTestController{depth: 10, frame: []byte{1, 2, 3}}
	beginRewind(g, c, nil)
	if !g.rewinding || !g.rewindOwnedPause || !c.paused || !c.enabled {
		t.Fatalf("begin: rewinding=%v owned=%v paused=%v enabled=%v", g.rewinding, g.rewindOwnedPause, c.paused, c.enabled)
	}
	endRewind(g, c)
	if g.rewinding || g.rewindOwnedPause || c.paused {
		t.Fatalf("end: rewinding=%v owned=%v paused=%v", g.rewinding, g.rewindOwnedPause, c.paused)
	}
}

func TestBeginRewindKeepsExternalPause(t *testing.T) {
	g := &glfwDriver{}
	c := &rewindTestController{paused: true, depth: 5, frame: []byte{1}}
	beginRewind(g, c, nil)
	if !g.rewinding || g.rewindOwnedPause {
		t.Fatalf("should not own pause when already paused")
	}
	endRewind(g, c)
	if !c.paused {
		t.Fatal("external pause should remain after rewind")
	}
}

func TestBeginRewindUnavailable(t *testing.T) {
	g := &glfwDriver{}
	c := &rewindTestController{ensureErr: errors.New("gba")}
	beginRewind(g, c, nil)
	if g.rewinding {
		t.Fatal("rewind should not start when EnsureRewind fails")
	}
}

func TestTickRewindCopiesFrame(t *testing.T) {
	g := &glfwDriver{rewinding: true}
	c := &rewindTestController{depth: 8, frame: []byte{9, 8, 7, 6}}
	frame := tickRewind(g, c, nil)
	if c.rewindCalls != 1 || c.lastRewindN != rewindFramesPerTick {
		t.Fatalf("rewindCalls=%d n=%d", c.rewindCalls, c.lastRewindN)
	}
	if string(frame) != string(c.frame) {
		t.Fatalf("frame = %v, want %v", frame, c.frame)
	}
	frame[0] = 0
	if c.frame[0] != 9 {
		t.Fatal("draw buffer must be a copy")
	}
}

func TestTickRewindAtLimit(t *testing.T) {
	g := &glfwDriver{rewinding: true}
	c := &rewindTestController{depth: 1, frame: []byte{1, 2}}
	frame := tickRewind(g, c, nil)
	if c.rewindCalls != 0 {
		t.Fatal("should not rewind past depth 1")
	}
	if len(frame) != 2 {
		t.Fatalf("expected current frame, got %v", frame)
	}
}

func TestStartupHelpMentionsRewind(t *testing.T) {
	if got := startupHelpText(); !strings.Contains(got, "Hold R") {
		t.Fatalf("startup help missing rewind binding:\n%s", got)
	}
}
