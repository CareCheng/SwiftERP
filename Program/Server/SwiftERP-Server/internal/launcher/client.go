package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"swifterp/internal/release"
)

const (
	addressEnv = "SWIFTERP_LAUNCHER_ADDRESS"
	tokenEnv   = "SWIFTERP_LAUNCHER_TOKEN"
)

type Client struct {
	address, token string
	http           *http.Client
}

func Child() *Client {
	address, token := os.Getenv(addressEnv), os.Getenv(tokenEnv)
	if address == "" || token == "" {
		return nil
	}
	return &Client{address, token, &http.Client{Transport: &http.Transport{}}}
}

func (c *Client) Ready(ctx context.Context, identity release.Identity) error {
	return c.Call(ctx, http.MethodPost, "/ready", identity, nil)
}

func (c *Client) Call(ctx context.Context, method, path string, input, output any) error {
	if path != "/ready" {
		timeout := 12 * time.Second
		if path == "/check" {
			timeout = 40 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	target, err := url.JoinPath(c.address, path)
	if err != nil {
		return err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		var message struct{ Error string }
		if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&message); err != nil || message.Error == "" {
			return fmt.Errorf("启动器请求失败（%d）", response.StatusCode)
		}
		return errors.New(message.Error)
	}
	if output != nil {
		return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(output)
	}
	return nil
}
