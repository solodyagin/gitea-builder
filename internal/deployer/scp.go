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

// copySCP передаёт обычный файл по SCP; закрытие SSH-соединения при отмене
// прерывает как передачу данных, так и ожидание подтверждения.
func copySCP(sshClient *ssh.Client, remote string, source io.Reader, size int64) error {
	name := path.Base(remote)
	if strings.ContainsAny(name, "\r\n\x00") {
		return errors.New("SCP filename contains a control character")
	}
	session, err := sshClient.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	session.Stderr = &stderr
	if err = session.Start("scp -t -- " + Quote(remote)); err != nil {
		return err
	}
	reader := bufio.NewReader(stdout)
	if err = scpAck(reader); err != nil {
		return err
	}
	if _, err = fmt.Fprintf(stdin, "C0755 %d %s\n", size, name); err != nil {
		return err
	}
	if err = scpAck(reader); err != nil {
		return err
	}
	if _, err = io.CopyN(stdin, source, size); err != nil {
		return err
	}
	if _, err = stdin.Write([]byte{0}); err != nil {
		return err
	}
	if err = scpAck(reader); err != nil {
		return err
	}
	if err = stdin.Close(); err != nil {
		return err
	}
	if err = session.Wait(); err != nil {
		return fmt.Errorf("scp: %w: %s", err, stderr.String())
	}
	return nil
}

// scpAck читает ответ SCP и возвращает ошибку при отрицательном подтверждении.
func scpAck(reader *bufio.Reader) error {
	code, err := reader.ReadByte()
	if err != nil {
		return err
	}
	if code == 0 {
		return nil
	}
	message, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	return fmt.Errorf("scp acknowledgement %d: %s", code, strings.TrimSpace(message))
}
