// focushelper-mcp bridges Magi's stdio MCP client to focus-helper's HTTP MCP
// server, so Magi can call focus-helper tools such as trigger_alert.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	url := os.Getenv("FOCUSHELPER_MCP_URL")
	if url == "" {
		url = "http://127.0.0.1:8089/mcp"
	}
	client := &http.Client{Timeout: 30 * time.Second}
	if err := bridge(os.Stdin, os.Stdout, url, client); err != nil {
		log.Fatal(err)
	}
}

// bridge forwards each newline-delimited JSON-RPC message from in to url and
// writes the response line to out. Notifications (no id) get no output.
func bridge(in io.Reader, out io.Writer, url string, client *http.Client) error {
	br := bufio.NewReaderSize(in, 1<<20)
	for {
		line, readErr := br.ReadString('\n')
		msg := strings.TrimSpace(line)
		if msg != "" {
			if err := forward(out, url, client, []byte(msg)); err != nil {
				log.Printf("focushelper-mcp: %v", err)
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return nil
			}
			return readErr
		}
	}
}

func forward(out io.Writer, url string, client *http.Client, msg []byte) error {
	deadline := time.Now().Add(30 * time.Second)
	var resp *http.Response
	var err error
	for {
		req, reqErr := http.NewRequest(http.MethodPost, url, bytes.NewReader(msg))
		if reqErr != nil {
			return fmt.Errorf("build mcp request: %w", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Focushelper-Source", "magi")
		resp, err = client.Do(req)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("post mcp: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read mcp response: %w", err)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("mcp status %d: %s", resp.StatusCode, body)
	}
	if _, err := out.Write(append(body, '\n')); err != nil {
		return err
	}
	return nil
}
