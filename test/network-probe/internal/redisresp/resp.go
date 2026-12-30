// Package redisresp implements the minimal RESP2 commands needed by the
// network probe (AUTH, PING, GET, SET) without external dependencies.
package redisresp

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Client is a minimal synchronous RESP2 client.
type Client struct {
	addr    string
	timeout time.Duration
	conn    net.Conn
	reader  *bufio.Reader
}

func Dial(addr string, timeout time.Duration) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	return &Client{addr: addr, timeout: timeout, conn: conn, reader: bufio.NewReader(conn)}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) call(args ...string) (string, error) {
	if err := c.conn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := io.WriteString(c.conn, b.String()); err != nil {
		return "", err
	}
	return c.readReply()
}

func (c *Client) readReply() (string, error) {
	line, err := c.reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) == 0 {
		return "", fmt.Errorf("empty RESP reply")
	}
	switch line[0] {
	case '+':
		return line[1:], nil
	case '-':
		return "", fmt.Errorf("redis error: %s", line[1:])
	case ':':
		return line[1:], nil
	case '$':
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return "", fmt.Errorf("invalid bulk length %q: %w", line, err)
		}
		if n < 0 {
			return "", ErrNil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(c.reader, buf); err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	default:
		return "", fmt.Errorf("unsupported RESP prefix %q", line[0])
	}
}

// ErrNil is returned when the Redis key does not exist.
var ErrNil = fmt.Errorf("redis key not found")

func (c *Client) Auth(password string) error {
	if password == "" {
		return nil
	}
	_, err := c.call("AUTH", password)
	return err
}

func (c *Client) Ping() (string, error) { return c.call("PING") }

func (c *Client) Get(key string) (string, error) { return c.call("GET", key) }

func (c *Client) Set(key, value string) (string, error) { return c.call("SET", key, value) }
