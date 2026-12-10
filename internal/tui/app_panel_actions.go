package tui

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/format"
)

// app_panel_actions.go opens what File > Open opens: a query file, or a
// picture file in a picture panel (gossms's app_panel_actions.go at
// 1613e24866d7, without the .sqlplan, whose PostgreSQL counterpart comes with
// the plan viewer, P12). Saving is app_query_actions.go's, closing and
// quitting app_panel_close.go's.

// openQueryFile runs File > Open: prompts for a path and loads its content into
// a new query panel, never the active one, as SSMS does. The panel's title then
// tracks the file's name. A file whose bytes sniff as a picture opens in a
// picture panel instead.
func (a *App) openQueryFile() {
	a.fileDialog().ShowOpen("Open Query File", "", func(path string) { a.openPath(path) })
}

// openPath is File > Open's body once a path is chosen, and what a file named
// on the command line opens through (OpenAtStartup). It returns the query
// panel it opened, nil for a picture or a failed read.
func (a *App) openPath(path string) *QueryPanel {
	data, err := os.ReadFile(path)
	if err != nil {
		a.setStatus(fmt.Sprintf("Open failed: %v", err))
		return nil
	}
	// By content, never by extension: a picture saved as .bin, or a
	// renamed .sql that is really a PNG, is still a picture.
	if _, ok := sniffPicture(data[:min(len(data), pictureSniffLen)]); ok {
		a.openPictureFile(path, data)
		return nil
	}
	a.queryPanelCnt++
	qp := NewQueryPanel(a, fmt.Sprintf("Query %d", a.queryPanelCnt))
	text, enc, eol, lossy := decodeTextFile(data)
	qp.editor.SetText(text)
	// Read back from the editor, never from text: SetText expands tabs, so
	// seeding savedText from the source marks a file with one tab in it
	// dirty the moment it opens, and closing it then prompts to save,
	// rewriting a file the user never touched.
	qp.markSaved()
	qp.filePath = path
	qp.fileEnc, qp.fileEOL = enc, eol
	if l, ok := format.LanguageForExt(filepath.Ext(path)); ok && l != format.LangSQL {
		qp.setLanguage(l)
	}
	a.panels.SetActiveIndex(a.panels.AddPanel(qp))
	a.focusPanels()
	if lossy {
		a.setStatus("Opened " + path + " — not valid UTF-8; undecodable bytes shown as � and saving will replace them")
	} else {
		a.setStatus("Opened " + path)
	}
	if sc, database := a.selectedConnTarget(); sc != nil {
		a.connectForQueryPanel(qp, sc, database, nil)
	}
	return qp
}

// OpenAtStartup names a file for Run to open before its first frame: what
// `pgms <file>.sql` starts with. Call it before Run.
func (a *App) OpenAtStartup(path string) {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	a.startupPath = path
}

// openStartupFile is Run's half of OpenAtStartup. No server is connected yet,
// so the panel opens disconnected and waits in startupPanel for the Connect
// dialog Run shows next: the first connect made there connects it too, as
// SSMS connects a double-clicked script's window once the user signs in.
func (a *App) openStartupFile() {
	if a.startupPath == "" {
		return
	}
	a.startupPanel = a.openPath(a.startupPath)
}

// connectStartupPanel gives the panel openStartupFile opened its own
// connection cloned from sc, the first server connected, once. A panel closed
// or connected by hand in the meantime is left alone.
func (a *App) connectStartupPanel(sc *db.ServerConn) {
	qp := a.startupPanel
	if qp == nil {
		return
	}
	a.startupPanel = nil
	if !a.panelHosted(qp) || qp.conn != nil || qp.connectingTo != "" {
		return
	}
	a.connectForQueryPanel(qp, sc, "", nil)
}

// openPictureFile shows an already-read picture file in its own PicturePanel,
// titled with the file's name. Like a picture cell it has no connection, and
// Save writes back to the file it came from.
func (a *App) openPictureFile(path string, data []byte) {
	pp := NewPicturePanelBytes(a, filepath.Base(path), data)
	pp.filePath = path
	a.panels.SetActiveIndex(a.panels.AddPanel(pp))
	a.focusPanels()
	a.setStatus("Opened " + path)
}
