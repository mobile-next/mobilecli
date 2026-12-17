package devices

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mobile-next/mobilecli/internal/avc2mp4"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// The process side of an avc capture, shared by every device whose encoder runs
// as a process the host starts and reads.

// avcReadSize is how much of the stream is read, and published, at once.
const avcReadSize = 64 << 10

// avcPreambleLimit is how much text may come before the video. adb
// exec-out carries AvcServer's stderr on the same stream, and some devices
// print linker or app_process warnings first.
const avcPreambleLimit = 4 << 10

var (
	errAvcProcessExited = errors.New("the screen capture stopped")
	errAvcNoVideo       = errors.New("the screen capture printed no video")
)

// avcProcess is one running encoder process, as the host sees it: AvcServer
// on an Android device, simcapture for an iOS simulator.
type avcProcess struct {
	stdout  io.ReadCloser   // the raw H.264 stream
	exited  <-chan struct{} // closed once the host-side process is gone
	exitErr func() error    // why it exited; read only after exited is closed
	kill    func()          // ends it everywhere it runs, returns once it is gone
}

// errAvcStartCancelled ends a capture that was stopped while its process was
// still starting.
var errAvcStartCancelled = errors.New("screen capture was stopped while it was starting")

// avcLaunch is what a launch came back with.
type avcLaunch struct {
	proc *avcProcess
	err  error
}

// runAvcProcess launches an encoder process and pumps its stdout into emit until
// it exits, then calls ended. It returns once video starts, or after grace while
// the process stays silent; a process that exits or prints only text before then
// fails the start with its own message. The returned stop kills the process; it
// does not wait for the reading goroutine, so it may be called from inside emit.
//
// Closing cancel ends the start at once with errAvcStartCancelled: a launch can
// hang (adb), and a silent process holds the start for its grace.
// A launch that lands after that is killed.
func runAvcProcess(launch func() (*avcProcess, error), grace time.Duration, cancel <-chan struct{}, emit func([]byte), ended func(error)) (func(), error) {
	// buffered, so a launch nobody waits for any more still finishes
	landed := make(chan avcLaunch, 1)
	go func() {
		proc, err := launch()
		landed <- avcLaunch{proc: proc, err: err}
	}()

	var proc *avcProcess
	select {
	case launched := <-landed:
		if launched.err != nil {
			return nil, launched.err
		}
		proc = launched.proc
	case <-cancel:
		abandonLaunch(landed)
		return nil, errAvcStartCancelled
	}
	stop := sync.OnceFunc(proc.kill)

	// both buffered and each sent at most once, so neither side blocks on the other
	outcome := make(chan error, 1)
	decision := make(chan bool, 1)
	go pumpAvcProcess(proc, stop, outcome, decision, emit, ended)

	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case err := <-outcome:
		if err != nil {
			decision <- false
			stop()
			return nil, err
		}
	case <-timer.C:
		utils.Verbose("screen capture agent has no video yet after %s, keeping the stream open", grace)
	case <-cancel:
		decision <- false
		stop()
		return nil, errAvcStartCancelled
	}

	decision <- true
	return stop, nil
}

// abandonLaunch gives up a launch whose capture was stopped. One that already
// came back is killed here, before the start returns and the next capture may
// begin. One still running is left to end by itself: launchUnlessStopped makes
// a stopped launch touch nothing more on the device and kill what it started.
func abandonLaunch(landed <-chan avcLaunch) {
	select {
	case launched := <-landed:
		if launched.err == nil {
			launched.proc.kill()
		}
	default:
		go killWhenLanded(landed)
	}
}

// killWhenLanded covers the instant between a launch's last look at its stop
// and its return: such a launch comes back with a server nobody wants.
func killWhenLanded(landed <-chan avcLaunch) {
	launched := <-landed
	if launched.err == nil {
		launched.proc.kill()
	}
}

// launchUnlessStopped runs the steps of a launch and then start, one launch at a
// time per device, and stops between them once cancel is closed.
//
// A capture that is stopped while a step still runs returns at once (see
// runAvcProcess), so the next capture of the device may already be starting
// when the step comes back. Carrying on would disturb that capture: on Android
// kill its server as a leftover or start a second one beside it, on a simulator
// take its control channel. A stopped launch therefore touches nothing more, and
// a process it had already started is killed before the lock is released.
func launchUnlessStopped(mu *sync.Mutex, cancel <-chan struct{}, start func() (*avcProcess, error), steps ...func() error) (*avcProcess, error) {
	mu.Lock()
	defer mu.Unlock()

	for _, step := range steps {
		if isClosed(cancel) {
			return nil, errAvcStartCancelled
		}
		if err := step(); err != nil {
			return nil, err
		}
	}

	if isClosed(cancel) {
		return nil, errAvcStartCancelled
	}
	proc, err := start()
	if err != nil {
		return nil, err
	}
	if isClosed(cancel) {
		proc.kill()
		return nil, errAvcStartCancelled
	}
	return proc, nil
}

// isClosed reports whether c is closed, without waiting.
func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// pumpAvcProcess reads the process's stdout. Whether video started is reported on
// outcome; runAvcProcess's decision says whether the start still stands, and
// nothing is emitted before it does.
func pumpAvcProcess(proc *avcProcess, stop func(), outcome chan<- error, decision <-chan bool, emit func([]byte), ended func(error)) {
	video, text, err := readUntilVideo(proc.stdout, avcPreambleLimit)
	if video == nil {
		failure := avcStartupError(proc, text, err)
		outcome <- failure
		// true: the start already returned after its grace, so this is the end
		if <-decision {
			stop()
			ended(failure)
		}
		return
	}
	if len(text) > 0 {
		utils.Verbose("screen capture agent printed before its video: %q", text)
	}

	outcome <- nil
	if !<-decision {
		return
	}

	emit(video)
	buffer := make([]byte, avcReadSize)
	for {
		n, err := proc.stdout.Read(buffer)
		if n > 0 {
			emit(buffer[:n])
		}
		if err != nil {
			stop()
			ended(avcEndError(proc, err))
			return
		}
	}
}

// readUntilVideo reads r until an H.264 start code appears, and returns the
// bytes from it on, together with any text printed before it. With no start
// code in the first limit bytes, or when r ends first, video is nil and err
// says why.
func readUntilVideo(r io.Reader, limit int) (video []byte, text []byte, err error) {
	buffer := make([]byte, avcReadSize)
	var window []byte // the last bytes read, which a split start code may span
	for {
		n, readErr := r.Read(buffer)
		window = append(window, buffer[:n]...)
		if at := avc2mp4.FindStartCode(window, 0); at >= 0 {
			text = append(text, window[:at]...)
			return bytes.Clone(window[at:]), text, nil
		}

		// keep what could be the start of a start code for the next read
		keep := min(len(window), 3)
		text = append(text, window[:len(window)-keep]...)
		window = bytes.Clone(window[len(window)-keep:])
		if len(text)+len(window) > limit {
			return nil, text[:min(len(text), limit)], errAvcNoVideo
		}
		if readErr != nil {
			return nil, append(text, window...), readErr
		}
	}
}

// avcEndError says why the process's stream ended. It never ends on its own
// while it is wanted, so even a clean exit is an error.
func avcEndError(proc *avcProcess, readErr error) error {
	<-proc.exited
	if exitErr := proc.exitErr(); exitErr != nil {
		return fmt.Errorf("%w: %w", errAvcProcessExited, exitErr)
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, os.ErrClosed) {
		return fmt.Errorf("%w: %w", errAvcProcessExited, readErr)
	}
	return errAvcProcessExited
}

// avcStartupError is why a process ended, or was given up on, before any
// video: the text it printed when there is some, or how it exited.
func avcStartupError(proc *avcProcess, text []byte, readErr error) error {
	message := strings.TrimSpace(string(text))
	if message == "" {
		if errors.Is(readErr, errAvcNoVideo) {
			return readErr
		}
		return avcEndError(proc, readErr)
	}
	return fmt.Errorf("failed to start the screen capture: %s", message)
}
