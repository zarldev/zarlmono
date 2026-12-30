package ui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

// File selection uses the thread's stable file index, never a visible row
// number. A chat deep link previews a revision without replacing the file pin.
type fileSelection struct {
	file            int
	filePinned      bool
	recordedMessage int // one-based, zero follows the latest revision
	collapsed       map[string]bool
	treeHidden      bool
}

func (s *conversation) selectedFile() int {
	if s.recordedMessage != 0 {
		return s.thread.FileIndex(s.thread.ChangeAt(s.recordedMessage - 1).Path)
	}
	if !s.filePinned {
		return s.thread.LastFile()
	}
	return s.file
}

func (s *conversation) selectFile(index int) {
	s.file, s.filePinned, s.recordedMessage = index, true, 0
}

type changeNode struct {
	path, name     string
	depth          int
	file           int // -1 for folders
	collapsed      bool
	added, removed string // counts for the latest revision of this path
	patch          string
}

// Visible rows are values owned by the shared widget. Accessibility, input
// and paint see the same projection even during a conversation switch.
type changeTree struct {
	order                  []int // sorted file indices, including paths in folded folders
	paths                  *f.VirtualList
	nodes                  []changeNode
	owner, count           int
	positions              map[int]int
	label                  *f.Property[string]
	multiple, older, newer *f.Property[bool]
	showTree               *f.Property[bool]
}

func (c *chats) changesView() f.Element {
	i := &c.inspector.changeTree
	i.owner = -1
	i.showTree = f.NewProperty(false)
	i.label = f.NewProperty("")
	i.multiple, i.older, i.newer = f.NewProperty(false), f.NewProperty(false), f.NewProperty(false)
	return f.NewVirtualList(f.VirtualListOptions{
		RowHeight: rowHeightCompact, FontFamily: f.MonospaceFont,
		AccessibleLabel: func(index int) string {
			node := i.nodes[index]
			name := transcript.EscapeToolInputControls(node.path)
			if node.file >= 0 {
				if node.added != "" {
					return name + " · " + node.added + " " + node.removed
				}
				return name
			}
			if node.collapsed {
				return "Expand folder " + name
			}
			return "Collapse folder " + name
		},
		OnPress: func(index int, _, _ float64) bool {
			if i.nodes[index].file >= 0 {
				return false
			}
			c.inspector.ui.FocusWidget("changed-files")
			c.toggleFolder(index)
			return true
		},
		OnSelect: c.selectChange,
		OnActivate: func(index int) {
			if i.nodes[index].file < 0 {
				c.toggleFolder(index)
				return
			}
			c.selectChange(index)
			c.inspector.ui.FocusWidget("inspect-body")
		},
		OnKey: c.changeTreeKey,
		Paint: func(r *f.Renderer, index int, b f.Rect, state f.VirtualRowState) {
			node := i.nodes[index]
			if state.Selected {
				r.Fill(b, 2, selection)
			} else if state.Hovered {
				r.Fill(b, 2, graphite)
			}
			if state.Focused {
				r.Fill(f.Rect{X: b.X, Y: b.Y, W: 2, H: b.H}, 0, focus)
			}
			indent := float64(spaceSM + min(8, node.depth)*14)
			b.X += indent
			b.W -= indent + spaceSM
			name := transcript.EscapeToolInputControls(node.name)
			if node.file < 0 {
				prefix := "▾ "
				if node.collapsed {
					prefix = "▸ "
				}
				r.Text(b, prefix+name, metaSize, headingWeight, steel, false)
				return
			}
			if node.added != "" {
				plus, _ := r.Measure(node.added, metaSize, 500)
				minus, _ := r.Measure(node.removed, metaSize, 500)
				if b.W > plus+minus+100*r.TextScale() {
					box := b
					box.X += b.W - minus
					box.W = minus
					r.Text(box, node.removed, metaSize, 500, salmon, false)
					box.X -= plus + spaceSM
					box.W = plus
					r.Text(box, node.added, metaSize, 500, sage, false)
					b.W = box.X - b.X - spaceSM
				}
			}
			paintToolLabel(r, b, name)
		},
	}).ID("changed-files").Into(&i.paths).Height(f.Px(rowHeightCompact)).BindVisible(i.showTree)
}

func (c *chats) changeTreeToggle() f.Element {
	return f.NewToggle("Show file tree", f.ToggleProps{
		Variant: f.Ghost, IconOnly: true, Icons: f.IconSlots{Leading: lucide.FolderTree},
		OnChange: func(visible bool) {
			c.items[c.current].treeHidden = !visible
			c.syncInspector()
		},
	}).ID("changes-tree-toggle").Small().BindChecked(c.inspector.showTree).
		BindVisible(c.inspector.files).WithTooltip("Show or hide the file tree").Size(compactActionSize, compactActionSize).NoShrink()
}

func (c *chats) revisionControls() f.Element {
	i := &c.inspector.changeTree
	return f.FlexRow(
		iconAction("revision-older", "Older recorded revision", lucide.ChevronLeft, func() { c.moveRevision(-1) }).BindEnabled(i.older),
		label("", steel).ID("revision-label").BindText(i.label).FontSize(metaSize).MinWidth(f.TextPx(62)).NoShrink(),
		iconAction("revision-newer", "Newer recorded revision", lucide.ChevronRight, func() { c.moveRevision(1) }).BindEnabled(i.newer),
	).BindVisible(i.multiple).Align(f.AlignCenter).NoShrink()
}

// Explicit file navigation expands just the target's ancestors. Passive
// updates never override a folder the user deliberately collapsed.
func (c *chats) revealChange(index int) {
	s := &c.items[c.current]
	path := filepath.ToSlash(s.thread.File(index).Path)
	for folder := range s.collapsed {
		if strings.HasPrefix(path, folder) {
			delete(s.collapsed, folder)
			c.inspector.changeTree.owner = -1
		}
	}
}

func (c *chats) browseFile(direction int) {
	s := &c.items[c.current]
	order := c.inspector.changeTree.order
	if s.thread.FileCount() == 0 {
		return
	}
	pos := slices.Index(order, s.selectedFile())
	file := order[(pos+direction+len(order))%len(order)]
	c.revealChange(file)
	s.selectFile(file)
	c.syncInspector()
}

func (c *chats) moveRevision(direction int) {
	s := &c.items[c.current]
	if s.thread.FileCount() == 0 {
		return
	}
	messages := s.thread.FileRevisions(s.selectedFile())
	at := s.revisionIndex(messages) + direction
	if at >= 0 && at < len(messages) {
		s.recordedMessage = messages[at] + 1
		c.syncInspector()
	}
}

func (s *conversation) revisionIndex(messages []int) int {
	if s.recordedMessage == 0 {
		return len(messages) - 1
	}
	index, _ := slices.BinarySearch(messages, s.recordedMessage-1)
	return index
}

func (c *chats) selectChange(index int) {
	i := &c.inspector.changeTree
	if index < 0 || index >= len(i.nodes) || i.owner != c.current {
		return
	}
	if file := i.nodes[index].file; file >= 0 {
		c.items[c.current].selectFile(file)
		c.syncInspector()
	}
}

func (c *chats) toggleFolder(index int) {
	s := &c.items[c.current]
	i := &c.inspector.changeTree
	node := i.nodes[index]
	if s.collapsed == nil {
		s.collapsed = make(map[string]bool)
	}
	if node.collapsed {
		delete(s.collapsed, node.path)
	} else {
		s.collapsed[node.path] = true
	}
	i.rebuild(&s.thread, s.collapsed, c.inspector.ui.TextScale())
	i.paths.Select(index)
}

func (c *chats) changeTreeKey(index int, key f.Key, mods f.Modifiers) bool {
	i := &c.inspector.changeTree
	if mods != (f.Modifiers{}) || index < 0 || index >= len(i.nodes) {
		return false
	}
	node := i.nodes[index]
	if node.file < 0 && ((key == f.KeyLeft && !node.collapsed) || (key == f.KeyRight && node.collapsed)) {
		c.toggleFolder(index)
		return true
	}
	if key == f.KeyLeft && node.depth > 0 {
		for j := index - 1; j >= 0; j-- {
			if i.nodes[j].depth < node.depth {
				i.paths.Select(j)
				return true
			}
		}
	}
	if key == f.KeyRight && node.file < 0 && index+1 < len(i.nodes) {
		i.paths.Select(index + 1)
		c.selectChange(index + 1)
		return true
	}
	return false
}

// Sort by component, preserving the literal recorded path as the lookup key.
// No filesystem access or cleaning: different record spellings remain distinct.
func (tree *changeTree) rebuild(t *session.Thread, collapsed map[string]bool, scale float64) {
	tree.count = t.FileCount()
	files := make([]changeNode, tree.count)
	for i := range files {
		path := t.File(i).Path
		files[i] = changeNode{file: i, path: path, name: filepath.ToSlash(path)}
	}
	slices.SortFunc(files, func(a, b changeNode) int { return cmp.Or(strings.Compare(a.name, b.name), cmp.Compare(a.file, b.file)) })
	tree.order = tree.order[:0]
	tree.nodes = tree.nodes[:0]
	tree.positions = make(map[int]int, tree.count)
	seen := make(map[string]bool)
filesLoop:
	for _, file := range files {
		tree.order = append(tree.order, file.file)
		full := file.name
		start := 0
		for {
			part, _, more := strings.Cut(full[start:], "/")
			if !more {
				break
			}
			start += len(part) + 1
			if part == "" && start != 1 {
				continue
			}
			folder := full[:start]
			if !seen[folder] {
				seen[folder] = true
				tree.nodes = append(tree.nodes, changeNode{file: -1, path: folder, name: part + "/", depth: file.depth, collapsed: collapsed[folder]})
			}
			if collapsed[folder] {
				continue filesLoop
			}
			file.depth++
		}
		file.name = full[start:]
		tree.positions[file.file] = len(tree.nodes)
		tree.nodes = append(tree.nodes, file)
	}
	tree.resize(scale)
	tree.paths.SetCount(len(tree.nodes))
}

func (tree *changeTree) resize(scale float64) {
	height := float64(len(tree.nodes)*rowHeightCompact) * scale
	tree.paths.Root().Flex.Height = f.Px(min(height, 7*rowHeightCompact))
}

func (c *chats) syncChanges() (session.Change, int, string) {
	tree := &c.inspector.changeTree
	s := &c.items[c.current]
	index := s.selectedFile()
	messages := s.thread.FileRevisions(index)
	at := s.revisionIndex(messages)
	change := s.thread.ChangeAt(messages[at])
	tree.multiple.Set(len(messages) > 1)
	tree.older.Set(at > 0)
	tree.newer.Set(at < len(messages)-1)
	tree.label.Set(fmt.Sprintf("Rev %d/%d", at+1, len(messages)))
	if tree.owner != c.current || tree.count != s.thread.FileCount() || tree.paths.Count() == 0 {
		tree.owner = c.current
		tree.rebuild(&s.thread, s.collapsed, c.inspector.ui.TextScale())
	} else {
		tree.resize(c.inspector.ui.TextScale())
	}
	if pos, visible := tree.positions[index]; visible && tree.paths.Selected() != pos {
		tree.paths.Select(pos)
	}
	// A new revision can arrive without changing the number of files.
	for pos, node := range tree.nodes {
		if node.file < 0 {
			continue
		}
		patch := s.thread.File(node.file).Diff
		if node.file == index {
			patch = change.Diff
		}
		if patch != node.patch {
			var stats line
			stats.diffStats(patch)
			tree.nodes[pos].patch = patch
			tree.nodes[pos].added, tree.nodes[pos].removed = stats.diffAdded, stats.diffRemoved
		}
	}
	position := slices.Index(tree.order, index) + 1
	heading := fmt.Sprintf("%d/%d  %s", position, len(tree.order), transcript.EscapeToolInputControls(change.Path))
	if s.recordedMessage != 0 {
		heading = "recorded  ·  " + transcript.EscapeToolInputControls(change.Path)
	}
	return change, messages[at], heading
}
