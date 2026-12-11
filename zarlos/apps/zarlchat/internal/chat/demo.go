package chat

import (
	"context"
	"errors"
	"image"
	"image/color"
	"time"
)

// Demo implements an entirely offline messaging fixture, with no files or sockets.
type Demo struct {
	*Book
	picture image.Image
}

// NewDemo seeds conversations and a generated image; no remote assets are used.
func NewDemo() *Demo {
	b := NewBook()
	b.SetConnection("Offline demo · nothing is sent", "", true, false)
	const alex = "Alex"
	const alexID = "demo:alex"
	now := time.Date(2026, 10, 29, 18, 42, 0, 0, time.Local)
	b.Put(Message{ID: "1", ChatID: alexID, Sender: alex, Text: "Found the perfect spot for the weekend.", At: now.Add(-4 * time.Minute)}, alex, false, false)
	b.Put(Message{ID: "2", ChatID: alexID, Sender: alex, Text: "Evening light by the water", Kind: "image", Image: true, At: now.Add(-3 * time.Minute)}, alex, false, false)
	b.Put(Message{ID: "3", ChatID: alexID, Sender: "You", Text: "That looks lovely. Shall we head over after six?", Mine: true, Status: "read", At: now.Add(-2 * time.Minute)}, alex, false, false)
	b.Put(Message{ID: "4", ChatID: alexID, Sender: alex, Text: "Absolutely 🌅\nBring your camera!", At: now}, alex, false, true)
	b.Put(Message{ID: "5", ChatID: "demo:family", Sender: "Mum", Text: "Dinner on Sunday?", At: now.Add(-time.Hour)}, "Family", true, true)
	b.Put(Message{ID: "6", ChatID: "demo:weekend", Sender: "Sam", Text: "I've added the route. See you Saturday.", At: now.Add(-2 * time.Hour)}, "Weekend plans", true, false)
	img := image.NewRGBA(image.Rect(0, 0, 640, 400))
	for y := range 400 {
		for x := range 640 {
			c := color.RGBA{uint8(25 + y/5), uint8(35 + y/6), uint8(65 + y/8), 255}
			if y > 210 {
				c = color.RGBA{uint8(30 + (400-y)/7), uint8(65 + (400-y)/6), uint8(85 + (400-y)/5), 255}
			}
			if (x-440)*(x-440)+(y-150)*(y-150) < 40*40 {
				c = color.RGBA{240, 190, 125, 255}
			}
			if y > 240+(x%130)/5 && y < 260+(x%130)/5 {
				c = color.RGBA{32, 52, 65, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	thumb := Thumbnail(img)
	for _, msg := range b.Messages(alexID) {
		if msg.Image {
			msg.Thumbnail = thumb
			b.Put(msg, alex, false, false)
		}
	}
	b.Put(Message{ID: "8", ChatID: alexID, Sender: alex, Text: "The same photo, shared again", Image: true, Kind: "image", Thumbnail: thumb, At: now.Add(-3*time.Minute + time.Second)}, alex, false, false)
	b.Put(Message{ID: "7", ChatID: "demo:family", Sender: "Mum", Text: "Sunday by the water", Video: true, Kind: "video", Duration: 12, Thumbnail: thumb, At: now.Add(-time.Hour + time.Minute)}, "Family", true, false)
	b.React(alexID, "4", []Reaction{{SenderID: "demo:alex", Text: "👍", At: now.Add(time.Second)}, {SenderID: "demo:you", Text: "👍", At: now.Add(2 * time.Second)}})
	return &Demo{b, img}
}

// Connect leaves the fixture offline.
func (d *Demo) Connect(context.Context) error { return nil }

// Send echoes an explicitly submitted draft into the demo only.
func (d *Demo) Send(_ context.Context, id, text string) error {
	d.Put(Message{ID: time.Now().Format("150405.000000000"), ChatID: id, Sender: "You", Text: text, Mine: true, Status: "demo", At: time.Now()}, "", false, false)
	return nil
}

// Image returns the generated fixture only for its image entry.
func (d *Demo) Image(_ context.Context, chatID, id string) (image.Image, error) {
	if chatID == "demo:alex" && (id == "2" || id == "8") {
		return d.picture, nil
	}
	return nil, errors.New("no image on this message")
}

// Close has no resources to release.
func (d *Demo) Close() error { return nil }
