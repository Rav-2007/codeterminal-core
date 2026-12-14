//go:build !windows

package tui

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// READING THE MOUSE'S SELECTION, WITH NOTHING INSTALLED (owner, 2026-12-14:
// "still i can't remove the selected using the backspace which is usually done
// in the system with the selected text").
//
// A drag in the terminal selects on the terminal's screen, and the terminal
// never tells the program. But the terminal also offers what it selected as
// the PRIMARY selection -- what a middle click pastes -- and any program on the
// same display can ask for it. On a Linux desktop that is the X server, or on
// Wayland the X server it runs for older programs (Xwayland), which passes the
// selection across. So this is a small X11 client: just enough of the protocol
// to ask for PRIMARY as UTF-8 text and read the answer -- no library, and no
// clipboard program, which the owner does not want installed
// (no-new-system-dependencies).
//
// The text read is only ever compared with the prompt (primarycut.go); it is
// not kept, shown or sent anywhere.
//
// No X display (a Mac, a console, Wayland with no Xwayland) is simply "no
// selection", and the prompt's backspace works as it always has.

// xPrimaryTimeout bounds every exchange: the owner of the selection may be slow
// or gone, and a key press must not wait on it for long.
const xPrimaryTimeout = 250 * time.Millisecond

// xPrimaryMax is the most of a selection read. A prompt is far smaller, so a
// longer selection cannot be in it.
const xPrimaryMax = 1 << 20

var xPrimary = struct {
	sync.Mutex
	c         *xConn
	failedAt  time.Time // the last failed connection: not tried again for a while
	retryWait time.Duration
}{retryWait: 10 * time.Second}

// readXPrimary is the text of the PRIMARY selection, and whether there is any.
func readXPrimary() (string, bool) {
	xPrimary.Lock()
	defer xPrimary.Unlock()
	if xPrimary.c == nil {
		if !xPrimary.failedAt.IsZero() && time.Since(xPrimary.failedAt) < xPrimary.retryWait {
			return "", false
		}
		c, err := dialXDisplay(os.Getenv("DISPLAY"))
		if err != nil {
			xPrimary.failedAt = time.Now()
			return "", false
		}
		xPrimary.c = c
	}
	text, err := xPrimary.c.primary()
	if err != nil {
		if !errors.Is(err, errNoSelection) {
			_ = xPrimary.c.close() // a broken connection is made again next time
			xPrimary.c = nil
		}
		return "", false
	}
	return text, true
}

var errNoSelection = errors.New("no PRIMARY selection as text")

// xConn is a connection to an X server with a window of its own to receive the
// selection on.
type xConn struct {
	c                net.Conn
	win              uint32
	utf8, prop, incr uint32
}

const (
	xAtomPrimary   = 1 // predefined atoms
	xOpCreateWin   = 1
	xOpInternAtom  = 16
	xOpGetProperty = 20
	xOpConvertSel  = 24
	xEvSelNotify   = 31
)

// dialXDisplay connects to the local display named like ":0", ":1.0" or
// "unix:0". A display on another machine is not this terminal's.
func dialXDisplay(display string) (*xConn, error) {
	num, ok := xDisplayNumber(display)
	if !ok {
		return nil, errors.New("no local X display")
	}
	path := "/tmp/.X11-unix/X" + num
	conn, err := net.DialTimeout("unix", path, xPrimaryTimeout)
	if err != nil {
		conn, err = net.DialTimeout("unix", "@"+path, xPrimaryTimeout) // Linux's abstract socket
		if err != nil {
			return nil, err
		}
	}
	name, data := xAuthCookie(xAuthorityFile(), num)
	c, err := xHandshake(conn, name, data)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// xDisplayNumber is the display number in a local DISPLAY value.
func xDisplayNumber(display string) (string, bool) {
	host, rest, ok := strings.Cut(display, ":")
	if !ok || (host != "" && host != "unix") {
		return "", false
	}
	num, _, _ := strings.Cut(rest, ".")
	if num == "" || strings.Trim(num, "0123456789") != "" {
		return "", false
	}
	return num, true
}

func xAuthorityFile() string {
	if f := os.Getenv("XAUTHORITY"); f != "" {
		return f
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".Xauthority")
}

// xAuthCookie is the MIT-MAGIC-COOKIE-1 for display num in an Xauthority file:
// entries of a 2-byte family, then address, display number, name and data,
// each a 2-byte big-endian length and its bytes. No file, or no entry, is no
// authorisation, which a server may still accept.
func xAuthCookie(file, num string) (name string, data []byte) {
	b, err := os.ReadFile(file) //nolint:gosec // the user's own Xauthority, named by XAUTHORITY or in their home
	if err != nil {
		return "", nil
	}
	field := func() ([]byte, bool) {
		if len(b) < 2 {
			return nil, false
		}
		n := int(binary.BigEndian.Uint16(b))
		if len(b) < 2+n {
			return nil, false
		}
		f := b[2 : 2+n]
		b = b[2+n:]
		return f, true
	}
	var fallback []byte
	for len(b) >= 2 {
		b = b[2:] // family: a local or any-address entry is what a unix socket uses
		_, ok1 := field()
		n, ok2 := field()
		nm, ok3 := field()
		d, ok4 := field()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			break
		}
		if string(nm) != "MIT-MAGIC-COOKIE-1" {
			continue
		}
		if string(n) == num {
			return string(nm), d
		}
		if len(n) == 0 && fallback == nil {
			fallback = d
		}
	}
	if fallback != nil {
		return "MIT-MAGIC-COOKIE-1", fallback
	}
	return "", nil
}

func pad4(n int) int { return (4 - n%4) % 4 }

// xHandshake opens the connection (little-endian), finds the first screen's
// root window, makes an input-only window to receive selections on, and
// interns the atoms the reads use.
func xHandshake(conn net.Conn, authName string, authData []byte) (*xConn, error) {
	le := binary.LittleEndian
	req := make([]byte, 12, 12+len(authName)+pad4(len(authName))+len(authData)+pad4(len(authData)))
	req[0] = 'l'
	le.PutUint16(req[2:], 11)
	le.PutUint16(req[6:], uint16(len(authName)))
	le.PutUint16(req[8:], uint16(len(authData)))
	req = append(req, authName...)
	req = append(req, make([]byte, pad4(len(authName)))...)
	req = append(req, authData...)
	req = append(req, make([]byte, pad4(len(authData)))...)
	_ = conn.SetDeadline(time.Now().Add(xPrimaryTimeout))
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(conn, head); err != nil {
		return nil, err
	}
	rest := make([]byte, int(le.Uint16(head[6:]))*4)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return nil, err
	}
	if head[0] != 1 {
		return nil, errors.New("the X server refused the connection")
	}
	if len(rest) < 32 {
		return nil, errors.New("short X setup reply")
	}
	base, mask := le.Uint32(rest[4:]), le.Uint32(rest[8:])
	vendor, formats := int(le.Uint16(rest[16:])), int(rest[21])
	at := 32 + vendor + pad4(vendor) + 8*formats
	if rest[20] == 0 || len(rest) < at+4 {
		return nil, errors.New("no X screen")
	}
	root := le.Uint32(rest[at:])

	c := &xConn{c: conn, win: base | (mask & (^mask + 1))}
	win := make([]byte, 32)
	win[0] = xOpCreateWin
	le.PutUint16(win[2:], 8)
	le.PutUint32(win[4:], c.win)
	le.PutUint32(win[8:], root)
	le.PutUint16(win[16:], 1) // 1x1
	le.PutUint16(win[18:], 1)
	le.PutUint16(win[22:], 2) // InputOnly: never drawn
	if _, err := conn.Write(win); err != nil {
		return nil, err
	}
	var err error
	if c.utf8, err = c.internAtom("UTF8_STRING"); err != nil {
		return nil, err
	}
	if c.prop, err = c.internAtom("MOCHIII_PRIMARY"); err != nil {
		return nil, err
	}
	if c.incr, err = c.internAtom("INCR"); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *xConn) close() error { return c.c.Close() }

// next reads one packet: a reply with its data, an event, or an error.
func (c *xConn) next() ([]byte, error) {
	p := make([]byte, 32)
	if _, err := io.ReadFull(c.c, p); err != nil {
		return nil, err
	}
	switch p[0] {
	case 0:
		return nil, errors.New("X error")
	case 1:
		extra := int(binary.LittleEndian.Uint32(p[4:])) * 4
		if extra > xPrimaryMax+64 {
			return nil, errors.New("X reply too long")
		}
		if extra > 0 {
			more := make([]byte, extra)
			if _, err := io.ReadFull(c.c, more); err != nil {
				return nil, err
			}
			p = append(p, more...)
		}
	}
	return p, nil
}

// reply is the next reply, past any events.
func (c *xConn) reply() ([]byte, error) {
	for {
		p, err := c.next()
		if err != nil || p[0] == 1 {
			return p, err
		}
	}
}

func (c *xConn) internAtom(name string) (uint32, error) {
	le := binary.LittleEndian
	req := make([]byte, 8, 8+len(name)+pad4(len(name)))
	req[0] = xOpInternAtom
	le.PutUint16(req[2:], uint16(2+(len(name)+pad4(len(name)))/4))
	le.PutUint16(req[4:], uint16(len(name)))
	req = append(req, name...)
	req = append(req, make([]byte, pad4(len(name)))...)
	_ = c.c.SetDeadline(time.Now().Add(xPrimaryTimeout))
	if _, err := c.c.Write(req); err != nil {
		return 0, err
	}
	p, err := c.reply()
	if err != nil {
		return 0, err
	}
	return le.Uint32(p[8:]), nil
}

// primary asks the selection's owner for PRIMARY as UTF-8 onto this window's
// property, waits for its answer, and reads the property (deleting it).
func (c *xConn) primary() (string, error) {
	le := binary.LittleEndian
	_ = c.c.SetDeadline(time.Now().Add(xPrimaryTimeout))
	req := make([]byte, 24)
	req[0] = xOpConvertSel
	le.PutUint16(req[2:], 6)
	le.PutUint32(req[4:], c.win)
	le.PutUint32(req[8:], xAtomPrimary)
	le.PutUint32(req[12:], c.utf8)
	le.PutUint32(req[16:], c.prop)
	if _, err := c.c.Write(req); err != nil {
		return "", err
	}
	for {
		p, err := c.next()
		if err != nil {
			return "", err
		}
		if p[0]&0x7f != xEvSelNotify {
			continue // a reply or event that is not the answer
		}
		if le.Uint32(p[20:]) == 0 {
			return "", errNoSelection // nobody owns it, or not as text
		}
		break
	}
	get := make([]byte, 24)
	get[0] = xOpGetProperty
	get[1] = 1 // delete it once read
	le.PutUint16(get[2:], 6)
	le.PutUint32(get[4:], c.win)
	le.PutUint32(get[8:], c.prop)
	le.PutUint32(get[20:], xPrimaryMax/4)
	if _, err := c.c.Write(get); err != nil {
		return "", err
	}
	p, err := c.reply()
	if err != nil {
		return "", err
	}
	if typ := le.Uint32(p[8:]); typ == c.incr || le.Uint32(p[12:]) > 0 {
		return "", errNoSelection // too long to be in a prompt
	}
	n := int(le.Uint32(p[16:])) * int(p[1]) / 8
	if 32+n > len(p) {
		return "", errors.New("short X property")
	}
	return string(p[32 : 32+n]), nil
}
