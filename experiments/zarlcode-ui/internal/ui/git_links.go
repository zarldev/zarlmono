package ui

import (
	"path/filepath"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

func (c *chats) gitLinks() f.Element {
	g := &c.inspector.gitReview
	g.gitLinkVisible = f.NewProperty(false)
	return f.Button("in Git").ID("changes-git").Small().Padding(4, 5).FontSize(12).Variant(f.Ghost).
		AccessibleName("Open selected path in Git").Description("Read the current Git diff; if both sides changed, open staged first").
		BindVisible(g.gitLinkVisible).OnClick(c.openGitPath)
}

func (c *chats) gitRecordedButton() f.Element {
	g := &c.inspector.gitReview
	g.recordedVisible = f.NewProperty(false)
	g.linkSession, g.selected = -1, -1
	return f.Button("recorded").ID("git-recorded").Small().Padding(4, 5).FontSize(12).Variant(f.Ghost).
		AccessibleName("Open latest recorded diff for this path").Description("Open the latest recorded snapshot from this session").
		BindVisible(g.recordedVisible).OnClick(c.openGitRecording)
}

// Called before the inspector renders, including on session and tab changes.
// The Git request never holds references to the current conversation.
func (c *chats) syncGitLinks() {
	g := &c.inspector.gitReview
	s := &c.items[c.current]
	visible := c.inspector.visible.Get()
	inGit := visible && s.tab == InspectorTabs.GIT
	if !inGit || g.linkSession != c.current {
		g.reset()
		g.linkSession = c.current
	}
	if inGit && g.body == "" {
		c.refreshGit("")
	}
	g.gitLinkVisible.Set(visible && c.selectedRecordedPath(s) != "")
	g.recordedVisible.Set(inGit && c.gitRecordingPath() != "")
}

func (c *chats) recordedGitPath(path string) string {
	relative := recordedWorktreePath(c.launch.Root, path)
	if child := c.items[c.current].gitChild; child != "" {
		suffix, ok := strings.CutPrefix(relative, child+"/")
		if !ok {
			return ""
		}
		return suffix
	}
	return relative
}

func (c *chats) selectedRecordedPath(s *conversation) string {
	switch s.tab {
	case InspectorTabs.CHANGES, InspectorTabs.DIFF, InspectorTabs.FILE:
	default:
		return ""
	}
	if s.thread.FileCount() == 0 {
		return ""
	}
	return c.recordedGitPath(s.thread.File(s.selectedFile()).Path)
}

func (c *chats) openGitPath() {
	s := &c.items[c.current]
	path := c.selectedRecordedPath(s)
	if path == "" {
		return
	}
	g := &c.inspector.gitReview
	c.rememberInspector()
	g.linkSession = c.current
	c.refreshGit(path)
	s.recordedMessage = 0
	s.tab = InspectorTabs.GIT
	c.showInspector(true)
}

func (c *chats) gitRecordingPath() string {
	g := &c.inspector.gitReview
	s := &c.items[c.current]
	if s.tab != InspectorTabs.GIT || g.linkSession != c.current || g.selected < 0 {
		return ""
	}
	entry := g.entries[g.selected]
	if entry.file.Untracked {
		return ""
	}
	for i := range s.thread.FileCount() {
		if c.recordedGitPath(s.thread.File(i).Path) == entry.file.Path {
			return entry.file.Path
		}
	}
	return ""
}

func (c *chats) openGitRecording() {
	path := c.gitRecordingPath()
	if path == "" {
		return
	}
	t := &c.items[c.current].thread
	// Use occurrence order in case the same path has been recorded by both a
	// relative and an absolute spelling. Open only the immutable snapshot.
	for message := t.Len() - 1; message >= 0; message-- {
		if c.recordedGitPath(t.ChangeAt(message).Path) == path {
			c.openRecorded(message, InspectorTabs.DIFF)
			return
		}
	}
}

// Match literal paths relative to this worktree, not basenames or rename
// sources. Do not follow symlinks or accept parent traversal as a path alias.
func recordedWorktreePath(root, path string) string {
	if root == "" || path == "" || strings.ContainsRune(path, 0) || strings.Contains("/"+filepath.ToSlash(path)+"/", "/../") {
		return ""
	}
	if filepath.IsAbs(path) {
		abs, err := filepath.Abs(root)
		if err != nil {
			return ""
		}
		path, err = filepath.Rel(abs, path)
		if err != nil {
			return ""
		}
	}
	if !filepath.IsLocal(path) || filepath.Clean(path) == "." {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(path))
}
