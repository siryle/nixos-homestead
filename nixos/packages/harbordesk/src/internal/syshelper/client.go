package syshelper

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

// Client calls harbordesk-syshelper over a restricted Unix domain socket.
type Client struct {
	SocketPath string
	Timeout    time.Duration
}

func NewClient(socketPath string) *Client {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = DefaultSocketPath
	}
	return &Client{
		SocketPath: socketPath,
		Timeout:    25 * time.Second,
	}
}

func (c *Client) SocketExists() bool {
	if c == nil || c.SocketPath == "" {
		return false
	}
	st, err := os.Stat(c.SocketPath)
	return err == nil && !st.IsDir()
}

func (c *Client) Call(ctx context.Context, action, actor string, payload any, out any) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	return c.CallWithTimeout(ctx, timeout, action, actor, payload, out)
}

func (c *Client) CallWithTimeout(ctx context.Context, timeout time.Duration, action, actor string, payload any, out any) error {
	if c == nil || c.SocketPath == "" {
		return fmt.Errorf("未配置 harbordesk-syshelper Socket")
	}
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var rawPayload json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		rawPayload = b
	}
	req := Request{Action: action, Actor: actor, Payload: rawPayload}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.SocketPath)
	if err != nil {
		return fmt.Errorf("无法连接 harbordesk-syshelper：%w", err)
	}
	defer conn.Close()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("发送请求失败：%w", err)
	}

	reader := bufio.NewReaderSize(io.LimitReader(conn, MaxRPCMessageBytes+1), 64*1024)
	respLine, err := reader.ReadBytes('\n')
	if len(respLine) > MaxRPCMessageBytes {
		return fmt.Errorf("助手响应超过最大允许大小 (%d 字节)", MaxRPCMessageBytes)
	}
	if err != nil {
		if err == io.EOF && len(respLine) >= MaxRPCMessageBytes {
			return fmt.Errorf("助手响应超过最大允许大小 (%d 字节)", MaxRPCMessageBytes)
		}
		return fmt.Errorf("读取助手响应失败：%w", err)
	}
	var resp Response
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return fmt.Errorf("助手响应格式错误：%w", err)
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "操作被 harbordesk-syshelper 拒绝"
		}
		return fmt.Errorf("%s", resp.Error)
	}
	if out != nil && len(resp.Data) > 0 {
		if err := json.Unmarshal(resp.Data, out); err != nil {
			return fmt.Errorf("解析助手数据失败：%w", err)
		}
	}
	return nil
}
