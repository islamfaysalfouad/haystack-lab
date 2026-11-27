package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// Cache is what the server needs from any in-memory cache.
// Errors from the cache are never fatal: the server falls back to disk.
type Cache interface {
	Get(key string) ([]byte, bool, error)
	Set(key string, val []byte, ttl time.Duration) error
	Delete(key string) error
	Close() error
}

// NoopCache is used when REDIS_ADDR is empty (cache disabled).
type NoopCache struct{}

func (NoopCache) Get(string) ([]byte, bool, error)        { return nil, false, nil }
func (NoopCache) Set(string, []byte, time.Duration) error { return nil }
func (NoopCache) Delete(string) error                     { return nil }
func (NoopCache) Close() error                            { return nil }

// RedisCache is a tiny Redis client (RESP protocol) using only the standard
// library: we need just three commands (GET, SET ... EX, DEL), so a full client
// library would be unnecessary weight.
type RedisCache struct {
	addr  string
	pool  chan net.Conn
	dial  time.Duration
	rwTTL time.Duration
}

func NewRedisCache(addr string, poolSize int) (*RedisCache, error) {
	c := &RedisCache{
		addr:  addr,
		pool:  make(chan net.Conn, poolSize),
		dial:  2 * time.Second,
		rwTTL: 2 * time.Second,
	}
	// Fail fast at startup if Redis is unreachable.
	if _, err := c.do("PING"); err != nil {
		return nil, fmt.Errorf("redis ping %s: %w", addr, err)
	}
	return c, nil
}

func (c *RedisCache) get() (net.Conn, error) {
	select {
	case conn := <-c.pool:
		return conn, nil
	default:
		return net.DialTimeout("tcp", c.addr, c.dial)
	}
}

func (c *RedisCache) put(conn net.Conn) {
	select {
	case c.pool <- conn:
	default:
		conn.Close()
	}
}

type reply struct {
	nil_ bool
	data []byte
}

func (c *RedisCache) do(args ...any) (reply, error) {
	conn, err := c.get()
	if err != nil {
		return reply{}, err
	}
	conn.SetDeadline(time.Now().Add(c.rwTTL))

	// Encode command as a RESP array of bulk strings.
	buf := []byte("*" + strconv.Itoa(len(args)) + "\r\n")
	for _, a := range args {
		var b []byte
		switch v := a.(type) {
		case string:
			b = []byte(v)
		case []byte:
			b = v
		case int:
			b = []byte(strconv.Itoa(v))
		default:
			conn.Close()
			return reply{}, fmt.Errorf("unsupported arg type %T", a)
		}
		buf = append(buf, "$"+strconv.Itoa(len(b))+"\r\n"...)
		buf = append(buf, b...)
		buf = append(buf, "\r\n"...)
	}
	if _, err := conn.Write(buf); err != nil {
		conn.Close()
		return reply{}, err
	}
	r, err := readReply(bufio.NewReader(conn))
	if err != nil {
		conn.Close() // connection state is unknown: do not reuse it
		return reply{}, err
	}
	c.put(conn)
	return r, nil
}

func readReply(r *bufio.Reader) (reply, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return reply{}, err
	}
	if len(line) < 3 {
		return reply{}, errors.New("short reply")
	}
	body := line[1 : len(line)-2]
	switch line[0] {
	case '+', ':':
		return reply{data: []byte(body)}, nil
	case '-':
		return reply{}, errors.New("redis: " + body)
	case '$':
		n, err := strconv.Atoi(body)
		if err != nil {
			return reply{}, err
		}
		if n < 0 {
			return reply{nil_: true}, nil
		}
		data := make([]byte, n+2) // payload + trailing \r\n
		if _, err := io.ReadFull(r, data); err != nil {
			return reply{}, err
		}
		return reply{data: data[:n]}, nil
	default:
		return reply{}, fmt.Errorf("unexpected reply type %q", line[0])
	}
}

func (c *RedisCache) Get(key string) ([]byte, bool, error) {
	r, err := c.do("GET", key)
	if err != nil {
		return nil, false, err
	}
	if r.nil_ {
		return nil, false, nil
	}
	return r.data, true, nil
}

func (c *RedisCache) Set(key string, val []byte, ttl time.Duration) error {
	_, err := c.do("SET", key, val, "EX", int(ttl.Seconds()))
	return err
}

func (c *RedisCache) Delete(key string) error {
	_, err := c.do("DEL", key)
	return err
}

func (c *RedisCache) Close() error {
	for {
		select {
		case conn := <-c.pool:
			conn.Close()
		default:
			return nil
		}
	}
}
