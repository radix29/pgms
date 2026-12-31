package tui

import (
	"path/filepath"

	"github.com/gdamore/tcell/v3"

	"github.com/radix29/tuikit/dialogs"
)

// ---------------------------------------------------------------------------
// Lazy dialog slots
// ---------------------------------------------------------------------------

// dialogOf returns a's one dialog of type T, building it with mk and
// registering it in a.modals on first use (dialogs.Lazy, which carries the
// rule: a shown but unregistered dialog is never drawn and never gets input).
// Every dialog App owns is reached through one of the accessor methods below,
// so a dialog is never built for a session that does not open it.
//
// One slot per type: two accessors may not return the same type (they would
// share one dialog). TestEveryDialogAccessorIsInEveryDialog checks that.
//
// UI goroutine only, like every dialog method; a background goroutine posts
// (postAndWake) before touching a dialog. statusHistoryDialog is the one
// exception, fed from background goroutines through logStatus, so it is an
// ordinary App field built in buildUI.
func dialogOf[T Dialog](a *App, mk func(*App) T) T {
	return dialogs.Lazy(&a.modals, func() T { return mk(a) })
}

// setScreen makes s the screen the UI draws on and every dialog centres on and
// sizes against: a.modals hands it to each dialog as dialogOf registers it, and
// to those already registered now. Dialog constructors take no screen.
func (a *App) setScreen(s tcell.Screen) {
	a.screen = s
	a.wake.SetScreen(s)
	a.events.Screen = s
	a.modals.SetScreen(s)
}

// builtDialog returns a's dialog of type T if one has been built, for code
// that only asks about an open dialog (is Key Diagnostics recording?) and must
// not build one to get the answer.
func builtDialog[T Dialog](a *App) (T, bool) {
	return dialogs.Built[T](&a.modals)
}

// appless adapts a constructor that takes nothing (tuikit's own dialogs) to
// dialogOf. No dialog constructor takes the screen: registering hands it the
// one a.modals holds (setScreen).
func appless[T Dialog](mk func() T) func(*App) T {
	return func(*App) T { return mk() }
}

// newAppKeyDiagDialog is Help > Key Diagnostics; its Copy button goes through
// the app's clipboard writer like every other copy. handleKey and handleMouse
// feed it while it is visible.
func newAppKeyDiagDialog(a *App) *dialogs.KeyDiagnosticsDialog {
	return dialogs.NewKeyDiagnosticsDialog(dialogs.KeyDiagnosticsSpec{OnCopy: a.copyWithStatus})
}

// newAppFileDialog is the file dialog Results To File and the picture
// panel's Save As pick their destination with; an existing file is
// overwritten only after a confirmation.
func newAppFileDialog(a *App) *dialogs.FileDialog {
	d := dialogs.NewFileDialog()
	d.OnConfirmOverwrite = func(path string, proceed func()) {
		a.confirmDialog().ShowConfirm("Confirm Save As",
			filepath.Base(path)+" already exists. Overwrite it?",
			func(confirmed bool) {
				if confirmed {
					proceed()
				}
			})
	}
	return d
}

// chooseSaveFile, chooseOpenFile, chooseOpenFiles and chooseFolder ask for a path
// on this machine: the desktop's own picker, or the File dialog where none can be
// shown or Options turns it off (tuikit's FileDialog.ShowNative*; gossms
// 889034e6). Every path pgMS asks for is local.
//
// The desktop's picker does not block the TUI, so panels close, queries run and
// dialogs are dismissed under it. onChoose must allow for that; wanted (nil for
// always) returning false drops the choice, for a dialog that has gone: it
// identifies the showing that asked, not just whether the dialog is visible.

func (a *App) chooseSaveFile(title, start string, onChoose func(path string), wanted func() bool) {
	a.pickerStarted(a.localFileDialog().ShowNativeSave(a.runner(), title, start, onChoose, wanted))
}

func (a *App) chooseOpenFile(title, start string, onChoose func(path string), wanted func() bool) {
	a.pickerStarted(a.localFileDialog().ShowNativeOpen(a.runner(), title, start, onChoose, wanted))
}

func (a *App) chooseOpenFiles(title, start string, onChoose func(paths []string)) {
	a.pickerStarted(a.localFileDialog().ShowNativeOpenMulti(a.runner(), title, start, onChoose, nil))
}

func (a *App) chooseFolder(title, start string, onChoose func(path string), wanted func() bool) {
	a.pickerStarted(a.localFileDialog().ShowNativeFolder(a.runner(), title, start, onChoose, wanted))
}

// localFileDialog is the File dialog with Options' "Always use the built-in file
// dialog" applied, read at each prompt.
func (a *App) localFileDialog() *dialogs.FileDialog {
	d := a.fileDialog()
	d.NoNative = a.cfg.BuiltInFileDialog
	return d
}

// pickerStarted says why nothing happened when a picker was already up, perhaps
// behind the terminal's window.
func (a *App) pickerStarted(ok bool) {
	if !ok {
		a.setStatus("A file window is already open: finish or cancel it first")
	}
}

// newAppProgressDialog is the progress dialog runWithProgress drives.
func newAppProgressDialog(*App) *dialogs.ProgressDialog {
	d := dialogs.NewProgressDialog()
	d.RevealDelay = progressRevealDelay
	d.CancellingText = "Cancelling — waiting for the server to stop"
	return d
}

// The accessors, one per dialog type, each the only handle on its dialog. A
// new one also goes in everyDialog (app_dialogs_test.go).
func (a *App) helpDialog() *HelpDialog       { return dialogOf(a, NewHelpDialog) }
func (a *App) optionsDialog() *OptionsDialog { return dialogOf(a, NewOptionsDialog) }
func (a *App) updateDialog() *UpdateDialog   { return dialogOf(a, NewUpdateDialog) }
func (a *App) keyDiagDialog() *dialogs.KeyDiagnosticsDialog {
	return dialogOf(a, newAppKeyDiagDialog)
}
func (a *App) propsDialog() *dialogs.PropertiesDialog {
	return dialogOf(a, appless(dialogs.NewPropertiesDialog))
}
func (a *App) connectDialog() *ConnectDialog       { return dialogOf(a, NewConnectDialog) }
func (a *App) deviceCodeDialog() *DeviceCodeDialog { return dialogOf(a, NewDeviceCodeDialog) }
func (a *App) findDialog() *FindReplaceDialog      { return dialogOf(a, NewFindReplaceDialog) }
func (a *App) findObjectDialog() *FindObjectDialog { return dialogOf(a, NewFindObjectDialog) }
func (a *App) whatIfDialog() *WhatIfDialog         { return dialogOf(a, NewWhatIfDialog) }
func (a *App) filterDialog() *FilterDialog         { return dialogOf(a, NewFilterDialog) }
func (a *App) propDialog() *PropDialog             { return dialogOf(a, NewPropDialog) }
func (a *App) noticesDialog() *NoticesDialog       { return dialogOf(a, NewNoticesDialog) }
func (a *App) profileDialog() *ProfileDialog       { return dialogOf(a, appless(NewProfileDialog)) }
func (a *App) confirmDialog() *dialogs.ConfirmDialog {
	return dialogOf(a, appless(dialogs.NewConfirmDialog))
}
func (a *App) alertDialog() *dialogs.AlertDialog {
	return dialogOf(a, appless(dialogs.NewAlertDialog))
}
func (a *App) promptDialog() *dialogs.PromptDialog {
	return dialogOf(a, appless(dialogs.NewPromptDialog))
}
func (a *App) confirmTypedDialog() *dialogs.TypedConfirmDialog {
	return dialogOf(a, appless(dialogs.NewTypedConfirmDialog))
}
func (a *App) progressDialog() *dialogs.ProgressDialog { return dialogOf(a, newAppProgressDialog) }
func (a *App) fileDialog() *dialogs.FileDialog         { return dialogOf(a, newAppFileDialog) }
func (a *App) newSchemaDialog() *NewSchemaDialog       { return dialogOf(a, NewNewSchemaDialog) }
func (a *App) newSequenceDialog() *NewSequenceDialog   { return dialogOf(a, NewNewSequenceDialog) }
func (a *App) newRoleDialog() *NewRoleDialog           { return dialogOf(a, NewNewRoleDialog) }
func (a *App) newDatabaseDialog() *NewDatabaseDialog   { return dialogOf(a, NewNewDatabaseDialog) }
func (a *App) newTablespaceDialog() *NewTablespaceDialog {
	return dialogOf(a, NewNewTablespaceDialog)
}
func (a *App) newExtensionDialog() *NewExtensionDialog { return dialogOf(a, NewNewExtensionDialog) }
func (a *App) newForeignServerDialog() *NewForeignServerDialog {
	return dialogOf(a, NewNewForeignServerDialog)
}
func (a *App) newPublicationDialog() *NewPublicationDialog {
	return dialogOf(a, NewNewPublicationDialog)
}
func (a *App) newSubscriptionDialog() *NewSubscriptionDialog {
	return dialogOf(a, NewNewSubscriptionDialog)
}
func (a *App) newUserMappingDialog() *NewUserMappingDialog {
	return dialogOf(a, NewNewUserMappingDialog)
}
func (a *App) newCronJobDialog() *NewCronJobDialog   { return dialogOf(a, NewNewCronJobDialog) }
func (a *App) newTableDialog() *NewTableDialog       { return dialogOf(a, NewNewTableDialog) }
func (a *App) importDataDialog() *ImportDataDialog   { return dialogOf(a, NewImportDataDialog) }
func (a *App) exportDataDialog() *ExportDataDialog   { return dialogOf(a, NewExportDataDialog) }
func (a *App) copyTableDialog() *CopyTableDialog     { return dialogOf(a, NewCopyTableDialog) }
func (a *App) newViewDialog() *NewViewDialog         { return dialogOf(a, NewNewViewDialog) }
func (a *App) newMatviewDialog() *NewMatviewDialog   { return dialogOf(a, NewNewMatviewDialog) }
func (a *App) newFunctionDialog() *NewFunctionDialog { return dialogOf(a, NewNewFunctionDialog) }
func (a *App) newProcedureDialog() *NewProcedureDialog {
	return dialogOf(a, NewNewProcedureDialog)
}
func (a *App) newTypeDialog() *NewTypeDialog       { return dialogOf(a, NewNewTypeDialog) }
func (a *App) newDomainDialog() *NewDomainDialog   { return dialogOf(a, NewNewDomainDialog) }
func (a *App) newIndexDialog() *NewIndexDialog     { return dialogOf(a, NewNewIndexDialog) }
func (a *App) newTriggerDialog() *NewTriggerDialog { return dialogOf(a, NewNewTriggerDialog) }
func (a *App) newPolicyDialog() *NewPolicyDialog   { return dialogOf(a, NewNewPolicyDialog) }
func (a *App) newEventTriggerDialog() *NewEventTriggerDialog {
	return dialogOf(a, NewNewEventTriggerDialog)
}
func (a *App) tasksDialog() *TasksDialog { return dialogOf(a, NewTasksDialog) }
func (a *App) generateScriptsDialog() *GenerateScriptsDialog {
	return dialogOf(a, NewGenerateScriptsDialog)
}
func (a *App) backupDialog() *BackupDialog   { return dialogOf(a, NewBackupDialog) }
func (a *App) restoreDialog() *RestoreDialog { return dialogOf(a, NewRestoreDialog) }
func (a *App) globalsDialog() *GlobalsDialog { return dialogOf(a, NewGlobalsDialog) }
func (a *App) backupHistoryDialog() *BackupHistoryDialog {
	return dialogOf(a, NewBackupHistoryDialog)
}
func (a *App) valueTreeDialog() *valueTreeDialog { return dialogOf(a, newValueTreeDialog) }
