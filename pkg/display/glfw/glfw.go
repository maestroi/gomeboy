//go:build !android

package glfw

import (
	"errors"
	"fmt"
	"github.com/go-gl/gl/v4.6-core/gl"
	"github.com/go-gl/glfw/v3.4/glfw"
	"github.com/maestroi/gomeboy/internal/io"
	"github.com/maestroi/gomeboy/pkg/display"
	"github.com/maestroi/gomeboy/pkg/emulator"
	"github.com/maestroi/gomeboy/pkg/log"
	"github.com/veandco/go-sdl2/sdl"
	"runtime"
	"sync"
	"time"
)

const aspectRatio = float32(160) / float32(144) // legacy GB/GBC aspect ratio\n\n// init registers the glfw display driver and locks the main goroutine to an
// OS thread so GLFW callbacks run on the main thread. It performs no GLFW,
// SDL, joystick, or OpenGL initialization: Start brings the subsystems up
// and Stop tears them down again.
func init() {
	// GLFW: this is needed to arrange for main to run on main thread
	runtime.LockOSThread()

	driver := &glfwDriver{}
	display.Install("glfw", driver, []display.DriverOption{
		{
			Name:        "fullscreen",
			Default:     false,
			Value:       &driver.fullscreen,
			Type:        "bool",
			Description: "Run in fullscreen mode",
		},
		{
			Name:        "scale",
			Default:     4.0,
			Value:       &driver.scale,
			Type:        "float",
			Description: "Scale the window by this factor",
		},
		{
			Name:        "maintain-aspect-ratio",
			Default:     false,
			Value:       &driver.maintainAspectRatio,
			Type:        "bool",
			Description: "Force the window to maintain the correct aspect ratio",
		},
	})
}

// Injectable initialization seams. The defaults call the real GLFW, SDL, and
// OpenGL entry points; tests substitute them so the driver lifecycle can be
// exercised without a display server.
var (
	glfwInit             = initGLFW
	glfwTerminate        = terminateGLFW
	getPrimaryMonitor    = primaryMonitor
	sdlInit              = initSDL
	sdlQuit              = quitSDL
	sdlNumJoysticks      = countJoysticks
	sdlJoystickOpen      = openJoystick
	enableJoystickEvents = enableJoystickEventState
	glInit               = initGL
	createWindow         = createGLFWWindow
	runRenderLoop        = defaultRenderLoop
)

func initGLFW() error { return glfw.Init() }

func terminateGLFW() { glfw.Terminate() }

func primaryMonitor() *glfw.Monitor { return glfw.GetPrimaryMonitor() }

func initSDL(flags uint32) error { return sdl.Init(flags) }

func quitSDL() { sdl.Quit() }

func countJoysticks() int { return sdl.NumJoysticks() }

func openJoystick(index int) joystick {
	j := sdl.JoystickOpen(index)
	if j == nil {
		return nil
	}
	return &sdlJoystick{j}
}

func enableJoystickEventState() { sdl.JoystickEventState(sdl.ENABLE) }

func initGL() error { return gl.Init() }

func createGLFWWindow(width, height int, title string) (window, error) {
	w, err := glfw.CreateWindow(width, height, title, nil, nil)
	if err != nil {
		return nil, err
	}
	return &glfwWindow{w}, nil
}

func defaultRenderLoop(g *glfwDriver, w window, c emulator.Controller, frames <-chan []byte, pressed, released chan<- io.Button) error {
	return g.renderLoop(w, c, frames, pressed, released)
}

var (
	joypadKeys = map[glfw.Key]io.Button{
		glfw.KeyA:         io.ButtonA,
		glfw.KeyB:         io.ButtonB,
		glfw.KeyDown:      io.ButtonDown,
		glfw.KeyUp:        io.ButtonUp,
		glfw.KeyLeft:      io.ButtonLeft,
		glfw.KeyRight:     io.ButtonRight,
		glfw.KeyEnter:     io.ButtonStart,
		glfw.KeyBackspace: io.ButtonSelect,
	}
	frontendKeys = map[glfw.Key]emulator.Button{
		glfw.KeyA:         emulator.ButtonA,
		glfw.KeyB:         emulator.ButtonB,
		glfw.KeyDown:      emulator.ButtonDown,
		glfw.KeyUp:        emulator.ButtonUp,
		glfw.KeyLeft:      emulator.ButtonLeft,
		glfw.KeyRight:     emulator.ButtonRight,
		glfw.KeyEnter:     emulator.ButtonStart,
		glfw.KeyBackspace: emulator.ButtonSelect,
		glfw.KeyQ:         emulator.ButtonL,
		glfw.KeyE:         emulator.ButtonR,
	}
)

// window wraps the GLFW window so the driver can be exercised without a
// display server.
type window interface {
	setAspectRatio(x, y int)
	setMonitor(m *glfw.Monitor, x, y, width, height, refreshRate int)
	makeContextCurrent()
	size() (width, height int)
	pos() (x, y int)
	shouldClose() bool
	setKeyCallback(callback func(w *glfw.Window, key glfw.Key, scancode int, action glfw.Action, mods glfw.ModifierKey))
	setSizeCallback(callback func(w *glfw.Window, width, height int))
	swapBuffers()
	close()
}

// glfwWindow adapts *glfw.Window to the window interface.
type glfwWindow struct {
	w *glfw.Window
}

func (g *glfwWindow) setAspectRatio(x, y int) { g.w.SetAspectRatio(x, y) }

func (g *glfwWindow) setMonitor(m *glfw.Monitor, x, y, width, height, refreshRate int) {
	g.w.SetMonitor(m, x, y, width, height, refreshRate)
}

func (g *glfwWindow) makeContextCurrent() { g.w.MakeContextCurrent() }

func (g *glfwWindow) size() (width, height int) { return g.w.GetSize() }

func (g *glfwWindow) pos() (x, y int) { return g.w.GetPos() }

func (g *glfwWindow) shouldClose() bool { return g.w.ShouldClose() }

func (g *glfwWindow) setKeyCallback(callback func(w *glfw.Window, key glfw.Key, scancode int, action glfw.Action, mods glfw.ModifierKey)) {
	g.w.SetKeyCallback(callback)
}

func (g *glfwWindow) setSizeCallback(callback func(w *glfw.Window, width, height int)) {
	g.w.SetSizeCallback(callback)
}

func (g *glfwWindow) swapBuffers() { g.w.SwapBuffers() }

func (g *glfwWindow) close() { g.w.Destroy() }

// joystick wraps the SDL joystick so the driver can be exercised without a
// physical controller (sdl.Joystick is an incomplete C type and cannot be
// allocated from Go).
type joystick interface {
	rumble(lowFreq, highFreq uint16, duration uint32)
	close()
}

// sdlJoystick adapts *sdl.Joystick to the joystick interface.
type sdlJoystick struct {
	j *sdl.Joystick
}

func (s *sdlJoystick) rumble(lowFreq, highFreq uint16, duration uint32) {
	s.j.Rumble(lowFreq, highFreq, duration)
}

func (s *sdlJoystick) close() { s.j.Close() }

// glfwDriver implements a barebones display driver using GLFW
// and the OpenGL API.
type glfwDriver struct {
	fullscreen          bool
	scale               float64
	maintainAspectRatio bool

	accelerometerX, accelerometerY float32
	windowSettings                 struct {
		width      int
		height     int
		xPos, yPos int
	}

	// Hold-to-rewind (R). Rewind history stays disabled until the key is used.
	rewinding        bool
	rewindOwnedPause bool
	rewindFrameBuf   []byte

	// lifecycle state, guarded by mu
	mu         sync.Mutex
	started    bool
	glfwInited bool
	sdlInited  bool
	glInited   bool
	monitor    *glfw.Monitor
	joystick   joystick
	window     window
}

// Start starts the display driver. It initializes the subsystems the driver
// needs (GLFW, monitor, SDL joysticks, window, OpenGL) and returns the first
// failure with subsystem context instead of exiting or panicking. Any
// subsystem that was initialized before the failure is released.
func (g *glfwDriver) Start(c emulator.Controller, frames <-chan []byte, pressed, released chan<- io.Button) error {
	g.mu.Lock()
	if g.started {
		g.mu.Unlock()
		return errors.New("glfw: driver already started")
	}
	g.started = true
	g.mu.Unlock()

	if err := g.initSubsystems(); err != nil {
		g.Stop()
		return err
	}

	err := g.run(c, frames, pressed, released)
	g.Stop()
	return err
}

// initSubsystems brings up GLFW, the primary monitor, and SDL (joystick and
// video, plus any connected joysticks). OpenGL is initialized in run after
// the window exists, because some platforms (Windows) require a window
// before the GL library can load.
func (g *glfwDriver) initSubsystems() error {
	if err := glfwInit(); err != nil {
		return fmt.Errorf("glfw: initialize: %w", err)
	}
	g.glfwInited = true

	mon := getPrimaryMonitor()
	if mon == nil {
		return fmt.Errorf("glfw: no primary monitor found")
	}
	g.monitor = mon

	if err := sdlInit(sdl.INIT_JOYSTICK | sdl.INIT_VIDEO); err != nil {
		return fmt.Errorf("sdl: initialize joystick and video: %w", err)
	}
	g.sdlInited = true

	if n := sdlNumJoysticks(); n > 0 {
		enableJoystickEvents()
		for i := 0; i < n; i++ {
			if j := sdlJoystickOpen(i); j != nil {
				g.joystick = j
			}
		}
	}

	return nil
}

// run creates the window, initializes OpenGL, and hands off to the render
// loop. It returns the first failure with subsystem context.
func (g *glfwDriver) run(c emulator.Controller, frames <-chan []byte, pressed, released chan<- io.Button) error {
	// create window
	frameWidth, frameHeight := controllerFrameSize(c)
	w, err := createWindow(int(float64(frameWidth)*g.scale), int(float64(frameHeight)*g.scale), "GomeBoy")
	if err != nil {
		return fmt.Errorf("glfw: create window: %w", err)
	}
	g.window = w

	if g.maintainAspectRatio {
		w.setAspectRatio(frameWidth, frameHeight)
	}
	// fullscreen
	if g.fullscreen {
		bestMode := g.bestMode()
		w.setMonitor(g.monitor, 0, 0, bestMode.Width, bestMode.Height, bestMode.RefreshRate)
	}

	w.makeContextCurrent()

	// Windows OS requires a window to be created before OpenGL can be initialized
	if err := glInit(); err != nil {
		return fmt.Errorf("opengl: initialize: %w", err)
	}
	g.glInited = true

	return runRenderLoop(g, w, c, frames, pressed, released)
}

// renderLoop sets up the OpenGL resources and input callbacks, then blocks in
// the draw loop until the window is closed.
func (g *glfwDriver) renderLoop(w window, c emulator.Controller, frames <-chan []byte, pressed, released chan<- io.Button) error {
	hud := newOSD()
	menu := &menu{}
	hud.Show(startupHelpText(), 8*time.Second)

	// initialize window settings
	g.windowSettings.width, g.windowSettings.height = w.size()
	g.windowSettings.xPos, g.windowSettings.yPos = w.pos()

	var texture uint32
	{
		gl.GenTextures(1, &texture)

		gl.BindTexture(gl.TEXTURE_2D, texture)
		gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
		gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)

		gl.BindImageTexture(0, texture, 0, false, 0, gl.WRITE_ONLY, gl.RGB8)
	}

	// setup event handling
	w.setKeyCallback(keyCallback(g, w, c, pressed, released, hud, menu))

	var fb uint32
	{
		gl.GenFramebuffers(1, &fb)
		gl.BindFramebuffer(gl.FRAMEBUFFER, fb)
		gl.FramebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0)

		gl.BindFramebuffer(gl.READ_FRAMEBUFFER, fb)
		gl.BindFramebuffer(gl.DRAW_FRAMEBUFFER, 0)
	}

	// handle resizing. The active core may change after a ROM drop, so the
	// render dimensions and aspect ratio are refreshed from the controller.
	frameWidth, frameHeight := controllerFrameSize(c)
	frameAspect := float32(frameWidth) / float32(frameHeight)
	targetWidth := int32(float64(frameWidth) * g.scale)
	targetHeight := int32(float64(frameHeight) * g.scale)
	var offsetX, offsetY int32
	updateTarget := func(width, height int) {
		if float32(width)/float32(height) > frameAspect {
			targetWidth = int32(float32(height) * frameAspect)
			targetHeight = int32(height)
		} else {
			targetWidth = int32(width)
			targetHeight = int32(float32(width) / frameAspect)
		}
		offsetX = (int32(width) - targetWidth) / 2
		offsetY = (int32(height) - targetHeight) / 2
	}
	w.setSizeCallback(func(_ *glfw.Window, width, height int) {
		updateTarget(width, height)
	})
	ww, wh := w.size()
	updateTarget(ww, wh)

	// draw refreshes the current Game Boy texture and overlays. A nil frame
	// reuses the last uploaded texture, which lets menus remain responsive
	// while emulation is paused.
	draw := func(frame []byte) {
		gl.Clear(gl.COLOR_BUFFER_BIT)
		if width, height := controllerFrameSize(c); width != frameWidth || height != frameHeight {
			frameWidth, frameHeight = width, height
			frameAspect = float32(frameWidth) / float32(frameHeight)
			if g.maintainAspectRatio {
				w.setAspectRatio(frameWidth, frameHeight)
			}
			ww, wh := w.size()
			updateTarget(ww, wh)
		}
		if frame != nil {
			gl.BindTexture(gl.TEXTURE_2D, texture)
			gl.TexImage2D(gl.TEXTURE_2D, 0, gl.RGB8, int32(frameWidth), int32(frameHeight), 0, gl.RGB, gl.UNSIGNED_BYTE, gl.Ptr(frame))
		}
		gl.BlitFramebuffer(0, 0, int32(frameWidth), int32(frameHeight), offsetX, offsetY+targetHeight, offsetX+targetWidth, offsetY, gl.COLOR_BUFFER_BIT, gl.NEAREST)

		width, height := w.size()
		hud.Draw(int32(width), int32(height))
		w.swapBuffers()
	}

	pollTicker := time.NewTicker(time.Millisecond * 20) // to handle when paused
	defer pollTicker.Stop()
	var sdlEvent sdl.Event
	// draw loop
	for {
		select {
		case f := <-frames:
			glfw.PollEvents()
			if w.shouldClose() {
				return nil
			}
			draw(f)
		case <-pollTicker.C:
			for sdlEvent = sdl.PollEvent(); sdlEvent != nil; sdlEvent = sdl.PollEvent() {
				switch t := sdlEvent.(type) {
				case *sdl.JoyAxisEvent:
					switch t.Axis {
					case 3: // x-axis
						g.accelerometerX = -(float32(t.Value) / 32768.0)
					case 4: // y-axis
						g.accelerometerY = -(float32(t.Value) / 32768.0)
					}
				}
			}

			glfw.PollEvents()
			if w.shouldClose() {
				return nil
			}
			if g.rewinding {
				if frame := tickRewind(g, c, hud); frame != nil {
					draw(frame)
				} else if c != nil && c.Paused() {
					draw(nil)
				}
				continue
			}
			if c != nil && c.Paused() {
				draw(nil)
			}
		}
	}
}

// keyCallback builds the window key handler. Escape opens an in-window menu;
// while the menu is open emulation is paused and Game Boy input is suppressed
// so arrows and Enter can navigate it. The optional menu parameter keeps the
// callback seam convenient for display-server-free tests.
func keyCallback(g *glfwDriver, w window, c emulator.Controller, pressed, released chan<- io.Button, hud *osd, menus ...*menu) func(*glfw.Window, glfw.Key, int, glfw.Action, glfw.ModifierKey) {
	menuState := &menu{}
	if len(menus) > 0 && menus[0] != nil {
		menuState = menus[0]
	}

	return func(_ *glfw.Window, key glfw.Key, scancode int, action glfw.Action, mods glfw.ModifierKey) {
		if action == glfw.Press && key == glfw.KeyEscape {
			if g.rewinding {
				endRewind(g, c)
			}
			if menuState.open {
				menuState.Close()
				if c != nil {
					c.Resume()
				}
			} else {
				menuState.Toggle()
				if c != nil {
					c.Pause()
				}
			}
			refreshMenu(hud, menuState, c, g.fullscreen)
			return
		}

		if menuState.open {
			if action == glfw.Press {
				switch key {
				case glfw.KeyUp:
					menuState.Move(-1)
					refreshMenu(hud, menuState, c, g.fullscreen)
				case glfw.KeyDown:
					menuState.Move(1)
					refreshMenu(hud, menuState, c, g.fullscreen)
				case glfw.KeyEnter, glfw.KeyKPEnter, glfw.KeySpace:
					executeMenuAction(g, w, c, hud, menuState)
				}
			}
			return
		}

		// Hold R to rewind: pause audio-driven stepping and scrub history.
		if key == glfw.KeyR {
			switch action {
			case glfw.Press, glfw.Repeat:
				beginRewind(g, c, hud)
			case glfw.Release:
				endRewind(g, c)
			}
			return
		}
		if g.rewinding {
			return
		}

		// Prefer the core-neutral input capability so GBA L/R can be delivered
		// directly. Legacy controllers keep using the original GB channels.
		if input, ok := c.(emulator.InputController); ok {
			if button, mapped := frontendKeys[key]; mapped {
				switch action {
				case glfw.Press:
					input.PressButton(button)
				case glfw.Release:
					input.ReleaseButton(button)
				}
			}
		} else if button, ok := joypadKeys[key]; ok {
			switch action {
			case glfw.Press:
				pressed <- button
			case glfw.Release:
				released <- button
			}
		}

		if action == glfw.Press {
			switch key {
			case glfw.KeyF11:
				toggleFullscreen(g, w)
			case glfw.KeyPause:
				togglePause(c)
			case glfw.KeyF5:
				if err := c.QuickSave(); err != nil {
					log.Errorf("quick save: %v", err)
					hud.Show("Save failed", 2*time.Second)
				} else {
					hud.Show("Saved", 1500*time.Millisecond)
				}
			case glfw.KeyF6:
				if err := c.QuickLoad(); err != nil {
					log.Errorf("quick load: %v", err)
					hud.Show("Load failed", 2*time.Second)
				} else {
					hud.Show("Loaded", 1500*time.Millisecond)
				}
			case glfw.KeyEqual, glfw.KeyKPAdd:
				c.SetSpeed(c.Speed() + 1)
				hud.Show(fmt.Sprintf("Speed %dx", c.Speed()), 1500*time.Millisecond)
			case glfw.KeyMinus, glfw.KeyKPSubtract:
				c.SetSpeed(c.Speed() - 1)
				hud.Show(fmt.Sprintf("Speed %dx", c.Speed()), 1500*time.Millisecond)
			}
		}
	}
}

const rewindFramesPerTick = 2

func beginRewind(g *glfwDriver, c emulator.Controller, hud *osd) {
	if g == nil || c == nil || g.rewinding {
		return
	}
	rw, ok := c.(emulator.RewindController)
	if !ok {
		if hud != nil {
			hud.Show("Rewind unavailable", 2*time.Second)
		}
		return
	}
	if err := rw.EnsureRewind(); err != nil {
		if hud != nil {
			hud.Show("Rewind unavailable", 2*time.Second)
		}
		return
	}
	if !c.Paused() {
		c.Pause()
		g.rewindOwnedPause = true
	}
	g.rewinding = true
	if hud != nil {
		if rw.RewindDepth() <= 1 {
			hud.Show("Rewind ready — release R and play", 2*time.Second)
		} else {
			hud.Show("Rewinding", 1500*time.Millisecond)
		}
	}
}

func endRewind(g *glfwDriver, c emulator.Controller) {
	if g == nil || !g.rewinding {
		return
	}
	g.rewinding = false
	if g.rewindOwnedPause && c != nil {
		c.Resume()
		g.rewindOwnedPause = false
	}
}

// tickRewind advances history backward while R is held. It returns a copied
// RGB frame for display, or nil when no new frame should be drawn.
func tickRewind(g *glfwDriver, c emulator.Controller, hud *osd) []byte {
	if g == nil || c == nil || !g.rewinding {
		return nil
	}
	rw, ok := c.(emulator.RewindController)
	if !ok {
		endRewind(g, c)
		return nil
	}
	if rw.RewindDepth() <= 1 {
		if hud != nil {
			hud.Show("Rewind limit", 1500*time.Millisecond)
		}
		return copyControllerFrame(g, c)
	}
	if err := rw.RewindFrames(rewindFramesPerTick); err != nil {
		if hud != nil {
			hud.Show("Rewind limit", 1500*time.Millisecond)
		}
		return copyControllerFrame(g, c)
	}
	return copyControllerFrame(g, c)
}

func copyControllerFrame(g *glfwDriver, c emulator.Controller) []byte {
	fp, ok := c.(emulator.FrameRGBProvider)
	if !ok {
		return nil
	}
	src := fp.FrameRGB()
	if len(src) == 0 {
		return nil
	}
	if cap(g.rewindFrameBuf) < len(src) {
		g.rewindFrameBuf = make([]byte, len(src))
	} else {
		g.rewindFrameBuf = g.rewindFrameBuf[:len(src)]
	}
	copy(g.rewindFrameBuf, src)
	return g.rewindFrameBuf
}

type resetter interface {
	Reset() error
}

func executeMenuAction(g *glfwDriver, w window, c emulator.Controller, hud *osd, menu *menu) {
	switch menu.Action() {
	case menuResume:
		menu.Close()
		if c != nil {
			c.Resume()
		}
	case menuQuickSave:
		if c != nil {
			if err := c.QuickSave(); err != nil {
				log.Errorf("quick save: %v", err)
				menu.SetStatus("Quick Save failed")
			} else {
				menu.SetStatus("State saved")
			}
		}
	case menuQuickLoad:
		if c != nil {
			if err := c.QuickLoad(); err != nil {
				log.Errorf("quick load: %v", err)
				menu.SetStatus("Quick Load failed")
			} else {
				menu.SetStatus("State loaded")
			}
		}
	case menuSpeed:
		if c != nil {
			c.SetSpeed(nextMenuSpeed(c.Speed()))
			menu.SetStatus(fmt.Sprintf("Speed set to %dx", c.Speed()))
		}
	case menuFullscreen:
		toggleFullscreen(g, w)
		if g.fullscreen {
			menu.SetStatus("Fullscreen enabled")
		} else {
			menu.SetStatus("Fullscreen disabled")
		}
	case menuReset:
		if r, ok := c.(resetter); ok {
			if err := r.Reset(); err != nil {
				log.Errorf("reset: %v", err)
				menu.SetStatus("Reset failed")
			} else {
				menu.SetStatus("Game reset")
			}
			// Reset reinitializes the emulator. Keep the menu-modal behavior
			// explicit so execution cannot resume behind the menu.
			c.Pause()
		}
	}
	refreshMenu(hud, menu, c, g.fullscreen)
}

func refreshMenu(hud *osd, menu *menu, c emulator.Controller, fullscreen bool) {
	if hud == nil {
		return
	}
	if menu.open {
		hud.Set(menu.Text(c, fullscreen))
		return
	}
	hud.Hide()
}

func nextMenuSpeed(current int) int {
	switch {
	case current < 2:
		return 2
	case current < 4:
		return 4
	case current < 8:
		return 8
	case current < 16:
		return 16
	default:
		return 1
	}
}

func togglePause(c emulator.Controller) {
	if c == nil {
		return
	}
	if c.Paused() {
		c.Resume()
	} else {
		c.Pause()
	}
}

func toggleFullscreen(g *glfwDriver, w window) {
	if g.fullscreen {
		w.setMonitor(nil, g.windowSettings.xPos, g.windowSettings.yPos, g.windowSettings.width, g.windowSettings.height, 60)
	} else {
		// store the current window settings before switching monitors
		g.windowSettings.width, g.windowSettings.height = w.size()
		g.windowSettings.xPos, g.windowSettings.yPos = w.pos()

		bestMode := g.bestMode()
		w.setMonitor(g.monitor, 0, 0, bestMode.Width, bestMode.Height, bestMode.RefreshRate)
	}
	g.fullscreen = !g.fullscreen
}

// Stop stops the display driver. It is idempotent: each resource is released
// only if it was initialized, so repeated calls and calls after a partially
// initialized Start are safe.
func (g *glfwDriver) Stop() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.window != nil {
		g.window.close()
		g.window = nil
	}
	if g.joystick != nil {
		g.joystick.close()
		g.joystick = nil
	}
	if g.sdlInited {
		sdlQuit()
		g.sdlInited = false
	}
	g.glInited = false
	if g.glfwInited {
		glfwTerminate()
		g.glfwInited = false
	}
	g.monitor = nil
	g.started = false

	return nil
}

func (g *glfwDriver) X() float32 {
	return g.accelerometerX
}

func (g *glfwDriver) Y() float32 {
	return g.accelerometerY
}

// Rumble triggers the connected joystick's rumble, if any.
func (g *glfwDriver) Rumble(lowFreq, highFreq uint16, duration uint32) {
	g.mu.Lock()
	joystick := g.joystick
	g.mu.Unlock()

	if joystick == nil {
		return
	}
	joystick.rumble(lowFreq, highFreq, duration)
}

func controllerFrameSize(c emulator.Controller) (width, height int) {
	if sized, ok := c.(emulator.FrameSizer); ok {
		width, height = sized.FrameSize()
		if width > 0 && height > 0 {
			return width, height
		}
	}
	return 160, 144
}

// bestMode returns the best video mode for the driver's monitor by choosing
// the highest resolution that is the closest match to the native aspect
// ratio of the monitor. This should provide a reasonable default for most
// monitors.
func (g *glfwDriver) bestMode() *glfw.VidMode {
	mon := g.monitor
	sizeX, sizeY := mon.GetPhysicalSize()
	monAspectRatio := float32(sizeX) / float32(sizeY)
	closestMatch := float32(0)

	modes := mon.GetVideoModes()
	var best = modes[len(modes)-1]
	for _, vm := range modes {
		// skip modes that aren't at least 60FPS
		if vm.RefreshRate < 60 {
			continue
		}

		// skip modes that have a worse aspect ratio match
		vmAspectRatio := float32(vm.Width) / float32(vm.Height)
		if monAspectRatio-vmAspectRatio > closestMatch {
			continue
		}

		closestMatch = vmAspectRatio - monAspectRatio
		best = vm
	}

	return best
}
