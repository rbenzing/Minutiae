package main

import (
	"bytes"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

type cable struct {
	io.Reader
	bytes.Buffer
}

func (c *cable) Read(p []byte) (int, error) { return c.Reader.Read(p) }

func TestPlaySahara(t *testing.T) {
	in, _ := hex.DecodeString("0d0000000c00000001000000" + "0f0000000c00000001000000" + "0d0000000c00000007000000" + "0700000008000000")
	c := &cable{Reader: bytes.NewReader(in)}
	err := play("sahara2", c, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no host should send") {
		t.Errorf("a restart was taken: %v", err)
	}
	want := "0e000000100000000100000004000000" + "78563412" + "0400000010000000000000001f000000"
	if got := hex.EncodeToString(c.Bytes()); !strings.HasPrefix(got, "0100000030000000") || got[96:] != want {
		t.Errorf("said %s", got)
	}
}

func TestPlayAT(t *testing.T) {
	c := &cable{Reader: strings.NewReader("AT+CGMM\rATD1\r")}
	if err := play("at", c, io.Discard); err != io.EOF || c.String() != "AT+CGMM\r\r\nModel 1\r\n\r\nOK\r\nATD1\r\r\nERROR\r\n" {
		t.Errorf("%q %v", c.String(), err)
	}
}
