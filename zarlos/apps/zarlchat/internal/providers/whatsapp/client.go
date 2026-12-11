// Package whatsapp adapts whatsmeow without exposing protocol types to the UI.
package whatsapp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
)

// Client owns its connection, temporary media and event callbacks. Session keys
// and bounded account-scoped history live in the private SQLite profile.
type Client struct {
	*chat.Book
	dir                string
	ctx                context.Context
	cancel             context.CancelFunc
	connectionCancel   context.CancelFunc
	mu                 sync.Mutex
	wg                 sync.WaitGroup
	closed, connecting bool
	revoked            bool
	imageSlot          chan struct{}
	client             *whatsmeow.Client
	db                 *sql.DB
	archive            *history.Store
	assets             *assets.Store
	account            string
	mediaVersion       uint64
	mediaHTTP          *http.Client
	transport          *http.Transport
	metadataLoaded     bool
	recovery           Recovery
	lock               *os.File
	handler            uint32
	media              map[string][]byte
	mediaOrder         []string
	groupNames         map[string]string
	communities        map[string]bool
	videos             map[string][]byte
	loginReconnect     chan struct{}
}

// New constructs a disconnected client without touching disk or network.
func New(parent context.Context, dir string) *Client {
	ctx, cancel := context.WithCancel(parent)
	return &Client{Book: chat.NewBook(), dir: dir, ctx: ctx, cancel: cancel, media: make(map[string][]byte), videos: make(map[string][]byte), groupNames: make(map[string]string), communities: make(map[string]bool), loginReconnect: make(chan struct{}, 1), imageSlot: make(chan struct{}, 1)}
}
func (c *Client) begin() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.wg.Add(1)
	return true
}

func privateFile(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	st, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if int64(stat.Uid) != int64(os.Getuid()) || stat.Nlink != 1 {
		return nil, errors.Join(errors.New("profile file must be owned by you and not hardlinked"), f.Close())
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.Join(errors.New("profile file must be regular and private (0600)"), f.Close())
	}
	return f, nil
}
func (c *Client) open(resumeOnly bool) (err error) {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return fmt.Errorf("create private profile: %w", err)
	}
	st, err := os.Lstat(c.dir)
	if err != nil {
		return err
	}
	var dirStat unix.Stat_t
	if err := unix.Lstat(c.dir, &dirStat); err != nil {
		return err
	}
	if int64(dirStat.Uid) != int64(os.Getuid()) {
		return errors.New("profile directory must be owned by you")
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("profile directory must be private (0700), not a symlink")
	}
	lock, err := privateFile(filepath.Join(c.dir, "session.lock"))
	if err != nil {
		return err
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.Join(errors.New("profile is already open in another process"), lock.Close())
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, lock.Close())
		}
	}()
	path := filepath.Join(c.dir, "session.db")
	file, err := privateFile(path)
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: path}
	q := uri.Query()
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	uri.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if err != nil {
			err = errors.Join(err, db.Close())
		}
	}()
	if err = prepareMetadata(c.ctx, db); err != nil {
		return fmt.Errorf("prepare conversation metadata: %w", err)
	}
	archive := history.New(db)
	if err = archive.Prepare(c.ctx); err != nil {
		return fmt.Errorf("prepare chat history: %w", err)
	}
	container := sqlstore.NewWithDB(db, "sqlite3", nil)
	if err = container.Upgrade(c.ctx); err != nil {
		return fmt.Errorf("prepare session database: %w", err)
	}
	var device *waStore.Device
	if resumeOnly {
		devices, loadErr := container.GetAllDevices(c.ctx)
		err = loadErr
		if err != nil {
			return err
		}
		if len(devices) == 0 {
			err = errNoSession
			return err
		}
		device = devices[0]
	} else {
		device, err = container.GetFirstDevice(c.ctx)
		if err != nil {
			return err
		}
	}
	client := whatsmeow.NewClient(device, nil)
	client.BackgroundEventCtx = c.ctx
	client.EnableAutoReconnect = false // foreground RetryConnection owns recovery and shutdown
	client.InitialAutoReconnect = false
	client.DisableLoginAutoReconnect = true // Connect owns the required post-pairing restart
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return errors.New("default HTTP transport is not a *http.Transport")
	}
	transport = transport.Clone()
	mediaHTTP := MediaHTTPClient(transport)
	client.SetMediaHTTPClient(mediaHTTP)
	mediaStore := assets.New(c.ctx, db, mediaFetcher{c})
	if err = mediaStore.Prepare(c.ctx); err != nil {
		err = errors.Join(err, mediaStore.Close())
		transport.CloseIdleConnections()
		return fmt.Errorf("prepare local media cache: %w", err)
	}
	client.AutoTrustIdentity = false
	client.UseRetryMessageStore = false
	client.EmitAppStateEventsOnFullSync = true
	client.EnableDecryptedEventBuffer = false
	c.mu.Lock()
	c.db, c.lock, c.client = db, lock, client
	c.archive = archive
	c.assets, c.mediaHTTP, c.transport = mediaStore, mediaHTTP, transport
	if device.ID != nil {
		c.account = device.ID.ToNonAD().String()
	}
	c.mu.Unlock()
	c.handler = client.AddEventHandler(c.event)
	if device.ID != nil {
		c.loadMetadata()
		c.refreshNames()
	}
	return nil
}

// Connect explicitly opens the private profile and connects. A fresh profile
// exposes rotating QR codes through Snapshot; it never uses ZapZap credentials.
func (c *Client) Connect(ctx context.Context) error {
	return c.connect(ctx, false, false)
}

func (c *Client) connect(ctx context.Context, resumeOnly, recovering bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.begin() {
		return context.Canceled
	}
	defer c.wg.Done()
	c.mu.Lock()
	if c.revoked {
		c.mu.Unlock()
		return errors.New("session revoked; restart before linking another device")
	}
	if c.connecting {
		c.mu.Unlock()
		return errors.New("connection already in progress")
	}
	c.connecting = true
	client := c.client
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.Book.FinishConnectionAttempt()
		c.connecting = false
		c.mu.Unlock()
	}()
	recovery := c.recovery.Snapshot()
	if !recovering && !recovery.Pending && !recovery.Stopped && client != nil && client.IsConnected() && client.IsLoggedIn() {
		c.SetConnection("Connected", "", true, false)
		return nil
	}
	c.SetConnection("Connecting…", "", false, true)
	if !recovering {
		c.recovery.Reset()
	}
	if recovering && client == nil {
		return errNoSession
	}
	if client == nil {
		if err := c.open(resumeOnly); err != nil {
			c.SetConnection("Profile unavailable · check private directory permissions", "", false, false)
			return err
		}
		c.mu.Lock()
		client = c.client
		c.mu.Unlock()
	}
	op, cancel := context.WithTimeout(c.ctx, 3*time.Minute)
	stopParent := context.AfterFunc(ctx, cancel)
	// Authentication can cancel a dial without giving the socket a short-lived
	// parent. On success this context survives until reconnect or Client.Close.
	connectionCtx, connectionCancel := context.WithCancel(c.ctx)
	c.mu.Lock()
	previousCancel := c.connectionCancel
	c.connectionCancel = connectionCancel
	c.mu.Unlock()
	if previousCancel != nil {
		previousCancel()
	}
	authenticated := false
	defer func() {
		if !authenticated {
			if ctx.Err() != nil {
				c.recovery.Stop()
			}
			connectionCancel()
			client.Disconnect()
		}
	}()
	stopDisconnect := context.AfterFunc(op, connectionCancel)
	defer func() { stopDisconnect(); stopParent(); cancel() }()
	var qr <-chan whatsmeow.QRChannelItem
	var err error
	client.Disconnect()
	if client.Store.ID == nil {
		if resumeOnly {
			return errNoSession
		}
		qr, err = client.GetQRChannel(op)
		if err != nil {
			c.SetConnection("Pairing unavailable · restart and retry", "", false, false)
			return err
		}
	}
	if err = client.ConnectContext(connectionCtx); err != nil {
		c.connectionFailure("Connection failed · c to retry")
		return err
	}
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-op.Done():
			client.Disconnect()
			c.connectionFailure("Connection cancelled or timed out · c to retry")
			return op.Err()
		case <-c.loginReconnect:
			client.Disconnect()
			if err = client.ConnectContext(connectionCtx); err != nil {
				c.connectionFailure("Linked, reconnect failed · c to retry")
				return err
			}
		case <-poll.C:
			if c.recovery.Snapshot().Stopped {
				return errors.New("connection recovery stopped")
			}
			if client.IsConnected() && client.IsLoggedIn() {
				c.loadMetadata()
				c.refreshNames()
				c.refreshGroups(op)
				if err := op.Err(); err != nil {
					return err
				}
				if c.recovery.Snapshot().Stopped || !client.IsConnected() || !client.IsLoggedIn() {
					return errors.New("connection interrupted during refresh")
				}
				authenticated = true
				c.SetConnection("Connected", "", true, false)
				return nil
			}
			state := c.Book.Snapshot()
			if !state.Busy && !state.Connected && !client.IsConnected() {
				return errors.New("connection was refused or interrupted")
			}
		case item, ok := <-qr:
			if !ok {
				qr = nil
				continue
			}
			switch item.Event {
			case "code":
				c.SetConnection("Phone → Linked devices → Link a device", item.Code, false, true)
			case "success":
				c.SetConnection("Linked · completing connection…", "", false, true)
			case "passkey-request", "passkey-confirmation":
				c.SetConnection("Continue linking on your phone", "", false, true)
			default:
				client.Disconnect()
				c.SetConnection("Pairing expired or refused · c to retry", "", false, false)
				return errors.New("pairing expired or refused")
			}
		}
	}
}
func (c *Client) chatKey(j types.JID) string {
	j = j.ToNonAD()
	if j.Server == types.HiddenUserServer {
		if pn, err := c.client.Store.LIDs.GetPNForLID(c.ctx, j); err == nil && !pn.IsEmpty() {
			j = pn.ToNonAD()
		}
	}
	return "whatsapp:" + j.String()
}
func (c *Client) event(raw any) {
	if !c.begin() {
		return
	}
	defer c.wg.Done()
	recovery := c.recovery.Observe(raw)
	switch e := raw.(type) {
	case *events.Connected:
		if recovery.Stopped {
			return
		}
		if c.client.Store.ID != nil {
			c.mu.Lock()
			c.account = c.client.Store.ID.ToNonAD().String()
			c.mu.Unlock()
		}
		c.SetConnection("Connected", "", true, false)
		c.loadMetadata()
	case *events.Picture:
		c.mu.Lock()
		account, store := c.account, c.assets
		c.mu.Unlock()
		if store != nil && account != "" {
			_ = store.Invalidate(c.ctx, account, chat.MediaRef{Kind: chat.Avatar, PersonID: c.chatKey(e.JID)})
		}
		c.mu.Lock()
		c.mediaVersion++
		c.mu.Unlock()
	case *events.Contact:
		c.refreshContact(e.JID, "")
	case *events.PushName:
		c.refreshContact(e.JID, e.NewPushName)
		if !e.JIDAlt.IsEmpty() {
			c.refreshContact(e.JIDAlt, e.NewPushName)
		}
	case *events.BusinessName:
		c.refreshContact(e.JID, e.NewBusinessName)
	case *events.AppStateSyncComplete:
		c.refreshNames()
	case *events.ManualLoginReconnect:
		select {
		case c.loginReconnect <- struct{}{}:
		default:
		}
	case *events.ConnectFailure, *events.StreamError, *events.StreamReplaced:
		c.SetConnection("Connection interrupted or refused · c to retry", "", false, false)
	case *events.ClientOutdated:
		c.SetConnection("WhatsApp client outdated · update required", "", false, false)
	case *events.TemporaryBan:
		c.SetConnection("Account temporarily restricted · use official client", "", false, false)
	case *events.KeepAliveTimeout:
		if !recovery.Stopped {
			status := "Connection unhealthy · c to reconnect"
			if recovery.Pending {
				status = "Connection unhealthy · reconnecting automatically"
			}
			c.SetConnection(status, "", false, false)
		}
	case *events.KeepAliveRestored:
		if !recovery.Stopped && !recovery.Pending && c.client.IsConnected() && c.client.IsLoggedIn() {
			c.SetConnection("Connected", "", true, false)
		}
	case *events.UndecryptableMessage, *events.IdentityChange:
		c.SetConnection("Message/identity verification unavailable · check your phone", "", c.client.IsLoggedIn(), false)
	case *events.Disconnected:
		if !recovery.Stopped {
			status := "Disconnected · c to reconnect"
			if recovery.Pending {
				status = "Disconnected · reconnecting automatically"
			}
			c.SetConnection(status, "", false, false)
		}
	case *events.LoggedOut:
		c.mu.Lock()
		c.revoked = true
		c.mu.Unlock()
		c.SetConnection("Session revoked · restart to link again", "", false, false)
	case *events.Message:
		c.ingest(e, false, "")
	case *events.HistorySync:
		for i, conv := range e.Data.GetConversations() {
			if i >= 64 {
				break
			}
			jid, err := types.ParseJID(conv.GetID())
			if err != nil {
				continue
			}
			for n, hm := range conv.GetMessages() {
				if c.ctx.Err() != nil {
					return
				}
				if n >= 100 {
					break
				}
				evt, err := c.client.ParseWebMessage(jid, hm.GetMessage())
				if err == nil {
					c.ingest(evt, true, conv.GetName())
				}
			}
			if conv.GetEphemeralExpiration() > 0 {
				c.MarkPrivate(c.chatKey(jid))
			}
			c.remember(c.chatKey(jid))
			c.recordChat(c.chatKey(jid))
		}
	case *events.Receipt:
		status := ""
		switch e.Type {
		case types.ReceiptTypeRead, types.ReceiptTypeReadSelf:
			status = "read"
		case types.ReceiptTypeDelivered:
			status = "delivered"
		}
		if status != "" {
			for _, id := range e.MessageIDs {
				c.Receipt(c.chatKey(e.Chat), id, status)
				c.record(c.chatKey(e.Chat), id)
			}
		}
	case *events.GroupInfo:
		if e.Ephemeral != nil && e.Ephemeral.IsEphemeral {
			c.MarkPrivate(c.chatKey(e.JID))
			c.remember(c.chatKey(e.JID))
		}
		if e.Name != nil {
			c.Name(c.chatKey(e.JID), e.Name.Name)
			c.mu.Lock()
			if len(c.groupNames) < 512 {
				c.groupNames["whatsapp:"+e.JID.ToNonAD().String()] = cleanName(e.Name.Name)
			}
			c.mu.Unlock()
			c.remember(c.chatKey(e.JID))
		}
	}
}
func (c *Client) ingest(e *events.Message, history bool, name string) {
	if e.Info.Chat.Server != types.DefaultUserServer && e.Info.Chat.Server != types.HiddenUserServer && e.Info.Chat.Server != types.GroupServer {
		return
	}
	if e.Message == nil {
		c.applyHistoryMetadata(e)
		return
	}
	if update, recognized, err := c.reactionDecoder().Live(c.ctx, e); recognized {
		if err == nil && !e.IsEphemeral && !e.IsViewOnce && !e.IsViewOnceV2 && !e.IsViewOnceV2Extension {
			c.applyReaction(update)
		}
		return
	}
	m := chat.Message{ID: e.Info.ID, ChatID: c.chatKey(e.Info.Chat), SenderID: c.chatKey(e.Info.Sender), At: e.Info.Timestamp, Mine: e.Info.IsFromMe}
	if c.client.Store.ID != nil {
		revoked, err := c.archive.Revoked(c.ctx, c.client.Store.ID.ToNonAD().String(), m.ChatID, m.ID)
		if err != nil || revoked {
			return
		}
	}
	m.Sender = c.personName(e.Info.Sender, e.Info.PushName)
	if m.Sender == "" {
		m.Sender = chat.FallbackName(m.SenderID)
	}
	if m.Mine {
		m.Sender = "You"
		m.Status = "sent"
	}
	if e.Info.IsGroup {
		name = c.groupName(m.ChatID, name)
	} else {
		push := ""
		if !m.Mine {
			push = e.Info.PushName
		}
		if resolved := c.personName(e.Info.Chat, push); resolved != "" {
			name = resolved
		}
	}
	msg := e.Message
	if p := msg.GetProtocolMessage(); p != nil {
		if p.GetType() == waE2E.ProtocolMessage_REVOKE {
			id := p.GetKey().GetID()
			c.Remove(m.ChatID, id)
			if c.client.Store.ID != nil {
				if err := c.archive.Delete(c.ctx, c.client.Store.ID.ToNonAD().String(), m.ChatID, id); err != nil && c.ctx.Err() == nil {
					c.SetConnection("History redaction unavailable · check profile storage", "", c.client.IsLoggedIn(), false)
				}
			}
			c.mu.Lock()
			delete(c.media, m.ChatID+"\x00"+id)
			delete(c.videos, m.ChatID+"\x00"+id)
			c.mu.Unlock()
			c.mu.Lock()
			store, account := c.assets, c.account
			c.mediaVersion++
			c.mu.Unlock()
			if store != nil {
				for _, kind := range []chat.MediaKind{chat.Photo, chat.Video, chat.Poster} {
					_ = store.Invalidate(c.ctx, account, chat.MediaRef{Kind: kind, ChatID: m.ChatID, MessageID: id})
				}
			}
		}
		if p.GetEphemeralExpiration() > 0 {
			c.MarkPrivate(m.ChatID)
			c.remember(m.ChatID)
		}
		return
	}
	if attachment, ok := DescribeMedia(msg, e.IsEphemeral || e.IsViewOnce || e.IsViewOnceV2 || e.IsViewOnceV2Extension); ok {
		m.Text, m.Kind, m.Image, m.Video, m.Duration, m.Thumbnail = attachment.Text, attachment.Kind, attachment.Image, attachment.Video, attachment.Duration, attachment.Thumbnail
		if m.Image || m.Video {
			c.storeAttachment(m.ChatID+"\x00"+m.ID, msg)
		}
	} else {
		m.Text = msg.GetConversation()
		if m.Text == "" {
			m.Text = msg.GetExtendedTextMessage().GetText()
		}
		if m.Text == "" {
			switch {
			case msg.GetAudioMessage() != nil:
				m.Text = "[Voice note / audio · open on phone]"
			case msg.GetDocumentMessage() != nil:
				m.Text = "[Document · open on phone]"
			case msg.GetStickerMessage() != nil:
				m.Text = "[Sticker · open on phone]"
			default:
				return
			}
			m.Kind = "unsupported"
		}
	}
	if m.Kind != "private" && m.Kind != "unsupported" {
		m.Text = mentionText(m.Text, msg, c.personName)
	}
	c.publishMessage(e, m, name, e.Info.IsGroup, !history)
	if !history {
		c.remember(m.ChatID)
		c.record(m.ChatID, m.ID)
	}
}

// Send sends once, retaining an uncertain result instead of automatically retrying.
func (c *Client) Send(ctx context.Context, id, text string) error {
	if !c.begin() {
		return context.Canceled
	}
	defer c.wg.Done()
	if !strings.HasPrefix(id, "whatsapp:") {
		return errors.New("invalid chat")
	}
	jid, err := types.ParseJID(strings.TrimPrefix(id, "whatsapp:"))
	if err != nil {
		return errors.New("invalid chat")
	}
	for _, conversation := range c.Book.Snapshot().Chats {
		if conversation.ID == id && conversation.Private {
			return errors.New("disappearing/view-once conversation: reply from your phone")
		}
	}
	text = chat.Safe(text)
	if strings.TrimSpace(text) == "" {
		return errors.New("empty message")
	}
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil || !client.IsConnected() || !client.IsLoggedIn() {
		return errors.New("not connected")
	}
	op, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	msgID := client.GenerateMessageID()
	c.Put(chat.Message{ID: msgID, ChatID: id, Sender: "You", Text: text, Mine: true, At: time.Now(), Status: "sending"}, "", jid.Server == types.GroupServer, false)
	c.remember(id)
	c.record(id, msgID)
	_, err = client.SendMessage(op, jid, &waE2E.Message{Conversation: proto.String(text)}, whatsmeow.SendRequestExtra{ID: msgID})
	if err != nil {
		c.Receipt(id, msgID, "uncertain")
		c.record(id, msgID)
		return errors.New("send outcome uncertain; check phone before sending again")
	}
	c.Receipt(id, msgID, "sent")
	c.record(id, msgID)
	return nil
}

// Image fetches only a selected image and decodes it with strict resource limits.
func (c *Client) downloadPhoto(ctx context.Context, id, msgID string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.begin() {
		return nil, context.Canceled
	}
	defer c.wg.Done()
	select {
	case c.imageSlot <- struct{}{}:
		defer func() { <-c.imageSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
	if c.client == nil || !c.client.IsLoggedIn() {
		return nil, chat.MediaError{Code: problemOffline, Message: "WhatsApp is disconnected; cached photos remain available"}
	}
	raw, err := c.attachment(c.ctx, id, msgID, false)
	if err != nil {
		return nil, chat.MediaError{Code: problemMetadata, Message: "Photo metadata is unavailable on this device"}
	}
	var media waE2E.ImageMessage
	if proto.Unmarshal(raw, &media) != nil {
		return nil, chat.MediaError{Code: problemMetadata, Message: "Invalid photo metadata"}
	}
	if media.GetFileLength() > 32<<20 {
		return nil, chat.MediaError{Code: problemSize, Message: "Photo exceeds the 32 MiB download limit"}
	}
	data, err := c.client.Download(LimitMediaContext(ctx, (32<<20)+32), &media)
	if err != nil {
		return nil, DownloadProblem(err, "Photo")
	}
	return data, nil
}

// Close prevents new work, cancels operations, disconnects and joins callbacks
// before closing the session database and releasing the profile lock.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.cancel()
	client := c.client
	c.mu.Unlock()
	c.recovery.Stop()
	if client != nil {
		client.Disconnect()
	}
	c.mu.Lock()
	store, transport := c.assets, c.transport
	c.mu.Unlock()
	var storeErr error
	if store != nil {
		storeErr = store.Close()
	}
	if transport != nil {
		transport.CloseIdleConnections()
	}
	c.wg.Wait()
	c.mu.Lock()
	client = c.client
	db, lock := c.db, c.lock
	c.media = nil
	c.mu.Unlock()
	if client != nil {
		client.RemoveEventHandler(c.handler)
		client.Disconnect()
	}
	err := storeErr
	if db != nil {
		err = errors.Join(err, db.Close())
	}
	if lock != nil {
		err = errors.Join(err, lock.Close())
	}
	return err
}
