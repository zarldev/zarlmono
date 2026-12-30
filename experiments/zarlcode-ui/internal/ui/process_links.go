package ui

import f "github.com/wailsapp/wails/v3/pkg/fluidui"

func (c *chats) processLinks() f.Element {
	i := &c.inspector
	links := []f.Element{
		f.Button("Launch call").ID("process-launch-call").Small().Variant(f.Ghost).
			WithTooltip("Inspect the tool call that launched this process").BindVisible(i.showProcessCall).OnClick(func() {
			if i.launchingCall != 0 {
				c.pinCall(i.launchingCall)
			}
		}),
		f.Button("Open preview").ID("process-preview").Small().Variant(f.Ghost).
			WithTooltip("Open the loopback address detected in this process's output").BindVisible(i.showProcessPreview).OnClick(c.openProcessPreview),
	}
	// Share the existing row so job controls do not displace the log viewport.
	return f.FlexRow(append(links, c.processActions()...)...).Gap(spaceXS).Align(f.AlignCenter).NoShrink().BindVisible(i.showProcessLinks)
}

func (c *chats) syncProcessLinks(id string) {
	i := &c.inspector
	s := &c.items[c.current]
	i.launchingCall = 0
	if id != "" {
		for call := s.thread.CallCount(); call > 0; call-- {
			if s.thread.Tool(call).Process == id {
				i.launchingCall = call
				break
			}
		}
	}
	hasCall := i.launchingCall != 0
	hasPreview := s.page.tails[id].page != ""
	i.showProcessCall.Set(hasCall)
	i.showProcessPreview.Set(hasPreview)
	i.showProcessLinks.Set(id != "")
}

func (c *chats) openProcessPreview() {
	s := &c.items[c.current]
	id := s.processID
	page := s.page.tails[id].page
	if page == "" || processIndex(s.thread.Processes(), id) < 0 {
		return
	}
	p := &c.preview
	p.offered = processPreview{id: id, page: page}
	p.address.Set(page)
	c.inspectTab(InspectorTabs.PREVIEW)
	c.openPage(c.inspector.ui)
}

func (c *chats) previewProcessLogs() {
	s := &c.items[c.current]
	id := c.preview.sourceID
	if id != "" && processIndex(s.thread.Processes(), id) >= 0 {
		s.processID = id
		c.inspectTab(InspectorTabs.PROCESSES)
	}
}
