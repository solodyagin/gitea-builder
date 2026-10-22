package deployer

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"golang.org/x/crypto/ssh"
)

// copySCP sends a regular file through the SCP sink protocol. Cancellation of the
// owning SSH connection interrupts both payload writes and acknowledgement reads.
func copySCP(cl *ssh.Client, remote string, src io.Reader, size int64) error {
	name := path.Base(remote)
	if strings.ContainsAny(name, "\r\n\x00") {
		return errors.New("SCP filename contains a control character")
	}
	s, e := cl.NewSession()
	if e != nil {
		return e
	}
	defer s.Close()
	in, e := s.StdinPipe()
	if e != nil {
		return e
	}
	out, e := s.StdoutPipe()
	if e != nil {
		return e
	}
	var stderr bytes.Buffer
	s.Stderr = &stderr
	if e = s.Start("scp -t -- " + Quote(remote)); e != nil {
		return e
	}
	r := bufio.NewReader(out)
	if e = scpAck(r); e != nil {
		return e
	}
	if _, e = fmt.Fprintf(in, "C0755 %d %s\n", size, name); e != nil {
		return e
	}
	if e = scpAck(r); e != nil {
		return e
	}
	if _, e = io.CopyN(in, src, size); e != nil {
		return e
	}
	if _, e = in.Write([]byte{0}); e != nil {
		return e
	}
	if e = scpAck(r); e != nil {
		return e
	}
	if e = in.Close(); e != nil {
		return e
	}
	if e = s.Wait(); e != nil {
		return fmt.Errorf("scp: %w: %s", e, stderr.String())
	}
	return nil
}

func scpAck(r *bufio.Reader) error {
	code, e := r.ReadByte()
	if e != nil {
		return e
	}
	if code == 0 {
		return nil
	}
	message, e := r.ReadString('\n')
	if e != nil {
		return e
	}
	return fmt.Errorf("scp acknowledgement %d: %s", code, strings.TrimSpace(message))
}
