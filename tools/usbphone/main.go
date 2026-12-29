// Command usbphone plays a phone on the device side of a USB serial port, for tools/usbphone/run.sh: a Qualcomm phone
// in emergency mode (sahara2, sahara3), a phone that takes AT commands (at) or one that says nothing (silent). It shares no code with
// internal/protocol, so that a mistake there is not repeated here.
//
//	usbphone sahara2|sahara3|at|silent DEVICE
package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: usbphone sahara2|sahara3|at|silent DEVICE")
		os.Exit(2)
	}
	port, err := os.OpenFile(os.Args[2], os.O_RDWR, 0) //nolint:gosec // the port is named by whoever runs the test
	if err == nil {
		err = play(os.Args[1], port, os.Stdout)
	}
	fmt.Fprintln(os.Stderr, "usbphone:", err)
	os.Exit(1)
}

func play(kind string, port io.ReadWriter, log io.Writer) error {
	switch kind {
	case "sahara2":
		return sahara(port, log, "02", map[string]string{
			"01": "78563412",
			"02": "31002000e1600400",
			"03": strings.Repeat("a1b2c3d4e5f60718293a4b5c6d7e8f900112233445566778899aabbccddeeff0", 3),
		})
	case "sahara3":
		return sahara(port, log, "03", map[string]string{
			"01": "efbeadde",
			"0a": "07000000" + strings.Repeat("00", 32) + "e1a01c00" + "5100" + "7707" + "00000000",
			"03": strings.Repeat("5a", 47) + "5b" + strings.Repeat("5a", 47) + "5b",
		})
	case "at":
		return at(port, log)
	case "silent":
		_, err := io.Copy(io.Discard, port)
		return err
	}
	return fmt.Errorf("unknown phone %q", kind)
}

// sahara says Hello once and then answers packets, all written here as hex.
func sahara(port io.ReadWriter, log io.Writer, version string, data map[string]string) error {
	say := func(s string) error {
		b, err := hex.DecodeString(s)
		if err != nil {
			return err
		}
		fmt.Fprintln(log, "phone:", s)
		_, err = port.Write(b)
		return err
	}
	hello := "01000000" + "30000000" + version + "000000" + "01000000" + "00040000" + "00000000" + strings.Repeat("00000000", 6)
	if err := say(hello); err != nil {
		return err
	}
	in := bufio.NewReader(port)
	for {
		head := make([]byte, 8)
		if _, err := io.ReadFull(in, head); err != nil {
			return err
		}
		size := map[byte]int{0x02: 48, 0x0c: 12, 0x0d: 12, 0x0f: 12}[head[0]]
		if size == 0 || int(head[4]) != size {
			return fmt.Errorf("a packet no host should send: %x", head)
		}
		rest := make([]byte, size-8)
		if _, err := io.ReadFull(in, rest); err != nil {
			return err
		}
		fmt.Fprintf(log, "host:  %x%x\n", head, rest)
		cmd := hex.EncodeToString(rest[:1])
		answer := "04000000" + "10000000" + "00000000" + "1f000000"
		switch {
		case head[0] == 0x02 && rest[12] == 3:
			answer = "0b000000" + "08000000"
		case head[0] == 0x0c && rest[0] == 0:
			answer = hello
		case head[0] == 0x0d && data[cmd] != "":
			answer = "0e000000" + "10000000" + cmd + "000000" + fmt.Sprintf("%02x000000", len(data[cmd])/2)
		case head[0] == 0x0f && data[cmd] != "":
			answer = data[cmd]
		}
		if err := say(answer); err != nil {
			return err
		}
	}
}

// at is a phone with echo on.
func at(port io.ReadWriter, log io.Writer) error {
	in := bufio.NewReader(port)
	for {
		q, err := in.ReadString('\r')
		if err != nil {
			return err
		}
		fmt.Fprintf(log, "host:  %q\n", q)
		answer, ok := map[string]string{
			"AT\r": "", "AT+CGMI\r": "Example Telecom\r\n\r\n", "AT+CGMM\r": "Model 1\r\n\r\n",
			"AT+CGMR\r": "1.00\r\n\r\n", "AT+CGSN\r": "490154203237518\r\n\r\n",
		}[q]
		end := "OK\r\n"
		if !ok {
			end = "ERROR\r\n"
		}
		if _, err := io.WriteString(port, q+"\r\n"+answer+end); err != nil {
			return err
		}
	}
}
