package proto

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"reflect"
	"sync"
	"time"
)

type Client struct {
	r ProtocolReader
	w ProtocolWriter
	v Version

	replyM     sync.Mutex
	writeM     sync.Mutex
	nextID     uint32                // protected by replyM
	awaitReply map[uint32]AwaitReply // protected by replyM
	timeout    time.Duration
	err        error // protected by replyM and writeM (hold one to read, hold both to write)
	writeErr   error // protected by writeM; rejects writes before terminal dispatch completes
	failure    sync.Once
	rw         io.ReadWriter
	done       chan struct{}

	callbackM sync.RWMutex
	Callback  func(interface{})
}

type send struct {
	index uint32
	data  []byte
}

func (c *Client) Version() Version {
	return c.v
}

func (c *Client) SetVersion(v Version) {
	c.v = c.v.Min(v)
}

func (c *Client) SetTimeout(t time.Duration) {
	c.timeout = t
}

// SetCallback installs a notification handler without racing protocol dispatch.
// The handler must not block waiting for another reply on this connection.
func (c *Client) SetCallback(callback func(interface{})) {
	c.callbackM.Lock()
	c.Callback = callback
	c.callbackM.Unlock()
}

func (c *Client) dispatch(message interface{}) {
	c.callbackM.RLock()
	callback := c.Callback
	c.callbackM.RUnlock()
	if callback != nil {
		callback(message)
	}
}

func (c *Client) Open(rw io.ReadWriter) {
	c.rw = rw
	c.done = make(chan struct{})
	//debug, _ := os.Create("debug")
	//c.r.r = io.TeeReader(rw, debug)
	c.r.r = bufio.NewReader(rw)
	c.w.w = rw
	c.v = Version(32)

	c.awaitReply = make(map[uint32]AwaitReply)
	go c.readLoop()
}

type AwaitReply struct {
	value interface{}
	reply chan<- error
}

func (c *Client) Request(req RequestArgs, rpl Reply) error {
	if rpl != nil && req.command() != rpl.IsReplyTo() {
		panic("pulse: wrong reply type")
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	reply := make(chan error, 1)
	c.replyM.Lock()
	if c.err != nil {
		c.replyM.Unlock()
		return c.err
	}
	tag := c.nextID
	c.nextID++
	c.awaitReply[tag] = AwaitReply{rpl, reply}
	c.replyM.Unlock()

	var buf bytes.Buffer
	w := ProtocolWriter{w: &buf}
	w.byte('L')
	w.uint32(req.command())
	w.byte('L')
	w.uint32(tag)
	w.value(req, c.v)
	w.flush()

	err := c.Send(0xFFFFFFFF, buf.Bytes())
	if err != nil {
		return err
	}

	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}

}

func (c *Client) Send(index uint32, data []byte) error {
	c.writeM.Lock()
	if c.err != nil || c.writeErr != nil {
		err := c.err
		if err == nil {
			err = c.writeErr
		}
		c.writeM.Unlock()
		return err
	}
	c.w.uint32(uint32(len(data)))
	c.w.uint32(index)
	c.w.uint64(0)
	c.w.uint32(0)
	c.w.flush()
	err := c.w.err
	if err == nil {
		var n int
		n, err = c.w.w.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
	}
	c.writeErr = err
	c.writeM.Unlock()
	if err != nil {
		// A partial packet cannot be followed by another native packet header.
		c.error(err)
	}
	return err
}

func (c *Client) readLoop() {
	defer close(c.done)
	for {
		length := c.r.uint32()
		index := c.r.uint32()
		offset := c.r.uint64()
		flags := c.r.uint32()
		_, _ = offset, flags
		if c.r.err != nil {
			c.error(c.r.err)
			return
		}
		if index == 0xFFFFFFFF {
			c.r.byte() // L
			op := c.r.uint32()
			c.r.byte() // L
			tag := c.r.uint32()
			var message interface{}
			switch op {
			case OpError:
				c.r.byte()
				err := Error(c.r.uint32())
				c.replyM.Lock()
				a, ok := c.awaitReply[tag]
				delete(c.awaitReply, tag)
				c.replyM.Unlock()
				if ok {
					a.reply <- err
				}
			case OpReply:
				c.replyM.Lock()
				a, ok := c.awaitReply[tag]
				delete(c.awaitReply, tag)
				c.replyM.Unlock()
				if ok {
					if a.value != nil {
						if reflect.TypeOf(a.value).Elem().Kind() == reflect.Slice {
							c.parseInfoList(a.value, int(length)-10)
						} else {
							c.r.value(a.value, c.v)
						}
					} else {
						c.r.advance(int(length) - 10)
					}
					a.reply <- nil
				} else {
					c.r.advance(int(length) - 10)
				}
			case OpRequest:
				message = &Request{}
			case OpOverflow:
				message = &Overflow{}
			case OpUnderflow:
				message = &Underflow{}
			case OpPlaybackStreamKilled:
				message = &PlaybackStreamKilled{}
			case OpRecordStreamKilled:
				message = &RecordStreamKilled{}
			case OpSubscribeEvent:
				message = &SubscribeEvent{}
			case OpPlaybackStreamSuspended:
				message = &PlaybackStreamSuspended{}
			case OpRecordStreamSuspended:
				message = &RecordStreamSuspended{}
			case OpPlaybackStreamMoved:
				message = &PlaybackStreamMoved{}
			case OpRecordStreamMoved:
				message = &RecordStreamMoved{}
			case OpClientEvent:
				message = &ClientEvent{}
			case OpPlaybackStreamEvent:
				message = &PlaybackStreamEvent{}
			case OpRecordStreamEvent:
				message = &RecordStreamEvent{}
			case OpStarted:
				message = &Started{}
			case OpPlaybackBufferAttrChanged:
				message = &PlaybackBufferAttrChanged{}
			default:
				fmt.Println(op)
				c.r.advance(int(length) - 10)
			}
			if message != nil {
				c.r.value(message, c.v)
				c.dispatch(message)
			}
		} else {
			buf := c.r.tmpbytes(int(length))
			c.dispatch(&DataPacket{index, buf})
			c.r.pos += int(length)
		}
	}
}

func (c *Client) error(err error) {
	c.failure.Do(func() {
		// Closing a transport first releases any concurrent blocked socket
		// write before acquiring writeM. Non-closing readers remain borrowed.
		if closer, ok := c.rw.(io.Closer); ok {
			closer.Close()
		}
		c.replyM.Lock()
		c.writeM.Lock()
		c.err = err
		c.writeM.Unlock()
		r := c.awaitReply
		c.awaitReply = make(map[uint32]AwaitReply)
		c.replyM.Unlock()
		for _, pending := range r {
			pending.reply <- err
		}
		c.dispatch(&ConnectionClosed{})
	})
}

// Done closes when the protocol reader loop exits. The transport owner must
// close or release its reader to terminate an outstanding blocking read.
func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) parseInfoList(value interface{}, length int) {
	start := c.r.pos
	for c.r.err == nil && c.r.pos-start < length {
		switch value := value.(type) {
		case *GetSinkInfoListReply:
			var v GetSinkInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetSourceInfoListReply:
			var v GetSourceInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetModuleInfoListReply:
			var v GetModuleInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetClientInfoListReply:
			var v GetClientInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetCardInfoListReply:
			var v GetCardInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetSinkInputInfoListReply:
			var v GetSinkInputInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetSourceOutputInfoListReply:
			var v GetSourceOutputInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		case *GetSampleInfoListReply:
			var v GetSampleInfoReply
			c.r.value(&v, c.v)
			*value = append(*value, &v)
		default:
			panic("wrong type")
		}
	}
}

type DataPacket struct {
	StreamIndex uint32
	Data        []byte
}

type ConnectionClosed struct{}
