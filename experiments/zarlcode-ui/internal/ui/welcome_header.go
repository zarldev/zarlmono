package ui

import (
	"image/color"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

func paintZarlcodeMark(r *f.Renderer, b f.Rect) {
	// Dux's Carbon Workspaces Z, in the original 32-unit coordinate space.
	polygon := func(tint color.NRGBA, points [][2]float64) {
		for i, pt := range points {
			points[i] = [2]float64{b.X + pt[0]*b.W/32, b.Y + pt[1]*b.H/32}
		}
		r.Polygon(points, tint)
	}
	polygon(ink, [][2]float64{
		{10, 5}, {29, 5}, {27, 10}, {12, 23}, {24, 23},
		{22.4, 27}, {3, 27}, {5, 22}, {20, 9}, {8.4, 9},
	})
	polygon(steel, [][2]float64{{5, 5}, {8, 5}, {6.4, 9}, {3.4, 9}})
	polygon(steel, [][2]float64{{25.6, 23}, {28.6, 23}, {27, 27}, {24, 27}})
}

func welcomeBrand() f.Element {
	return f.FlexRow(
		f.NewCustom(paintZarlcodeMark).Width(f.TextPx(64)).Height(f.TextPx(64)).NoShrink(),
		chromeText("Zarlcode", ink).ID("welcome-wordmark").FontSize(48).Weight(700),
	).Align(f.AlignCenter).AlignSelf(f.AlignCenter).Gap(spaceMD).Padding(spaceLG, 0).NoShrink()
}

func (c *chats) welcomeHeader(u *f.UI) f.Element {
	return topBar("welcome-header",
		f.NewCustom(paintZarlcodeMark).Size(brandMarkSize, brandMarkSize).NoShrink(),
		chromeHeading("").ID("start-workspace").BindText(c.startPage.root).Grow(1),
		chromeText("", muted).ID("session-totals").BindText(c.startPage.counts).FontSize(metaSize).MinWidth(f.Px(40)).BindVisible(c.startPage.hasSessions),
		c.recoveryButton(u), c.alertSwitch(u),
		c.settingsButton(u, "start-settings"),
	)
}
