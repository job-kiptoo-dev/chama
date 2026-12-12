package ui

import (
	"context"
	"errors"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"chama/app/internal/client"
	"chama/app/internal/money"
)

// membersView is the Members tab state. Like the rest of Treasurer it is
// touched only on the Fyne UI goroutine.
type membersView struct {
	chama        *client.Chama   // nil when no chama is set up
	items        []client.Member // as last loaded (archived only if showArchived)
	loaded       bool
	showArchived bool
	seq          int // increments per load so stale results are dropped

	header       *widget.Label
	status       *widget.Label
	setupBox     *fyne.Container
	chamaBox     *fyne.Container
	archivedChk  *widget.Check
	list         *widget.List
	setupMessage *widget.Label
}

func (t *Treasurer) buildMembers() fyne.CanvasObject {
	mv := &t.members
	mv.header = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	mv.header.Truncation = fyne.TextTruncateEllipsis
	mv.status = widget.NewLabel("")
	mv.status.Wrapping = fyne.TextWrapWord

	mv.setupMessage = widget.NewLabel("No chama set up yet")
	setup := widget.NewButtonWithIcon("Set up chama", theme.ContentAddIcon(), func() { t.askChama(nil) })
	setup.Importance = widget.HighImportance
	mv.setupBox = container.NewVBox(mv.setupMessage, setup)
	mv.setupBox.Hide()

	edit := widget.NewButtonWithIcon("Edit", theme.DocumentCreateIcon(), func() {
		if mv.chama != nil {
			ch := *mv.chama
			t.askChama(&ch)
		}
	})
	add := widget.NewButtonWithIcon("Add member", theme.ContentAddIcon(), t.askAddMember)
	mv.archivedChk = widget.NewCheck("Show archived", t.onShowArchived)

	mv.list = widget.NewList(
		func() int { return len(mv.items) },
		func() fyne.CanvasObject { return newTwoLineRow() },
		func(id widget.ListItemID, o fyne.CanvasObject) {
			row, ok := o.(*twoLineRow)
			if !ok || id < 0 || id >= len(mv.items) {
				return
			}
			title, detail := memberRowText(mv.items[id])
			row.set(title, "", detail, "")
		},
	)
	mv.list.OnSelected = func(id widget.ListItemID) {
		mv.list.Unselect(id)
		if id >= 0 && id < len(mv.items) {
			t.openMemberDialog(mv.items[id])
		}
	}

	top := container.NewVBox(
		container.NewBorder(nil, nil, nil, container.NewHBox(edit, add), mv.header),
		mv.archivedChk,
	)
	mv.chamaBox = container.NewBorder(top, nil, nil, nil, mv.list)
	mv.chamaBox.Hide()
	return container.NewBorder(container.NewVBox(mv.status, mv.setupBox), nil, nil, nil, mv.chamaBox)
}

// loadRegistry loads the chama and its members in the background. It does
// nothing until the settings are configured (refresh reports that).
func (t *Treasurer) loadRegistry() {
	b, err := t.backendFromPrefs()
	if err != nil {
		return
	}
	mv := &t.members
	mv.seq++
	seq := mv.seq
	include := mv.showArchived
	mv.status.SetText("Loading…")
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		var (
			chama *client.Chama
			ms    []client.Member
		)
		ch, err := b.GetChama(ctx)
		switch {
		case errors.Is(err, client.ErrChamaNotFound):
			err = nil
		case err == nil:
			chama = &ch
			ms, err = b.ListMembers(ctx, include)
		}
		fyne.Do(func() { t.applyRegistry(seq, chama, ms, err) })
	})
}

func (t *Treasurer) applyRegistry(seq int, chama *client.Chama, ms []client.Member, err error) {
	mv := &t.members
	if seq != mv.seq {
		return // a newer load has started; drop this result
	}
	if err != nil {
		// refresh shows the dialog for the same failure; only note it here.
		f := friendlyError(err)
		mv.status.SetText(f.title)
		if f.toSettings {
			t.tabs.Select(t.settingsTab)
		}
		return
	}
	mv.chama = chama
	mv.items = ms
	mv.loaded = true
	if chama == nil {
		mv.items = nil
		mv.header.SetText("")
		mv.status.SetText("")
		mv.chamaBox.Hide()
		mv.setupBox.Show()
	} else {
		mv.header.SetText(chamaHeaderText(*chama))
		mv.setupBox.Hide()
		mv.chamaBox.Show()
		if len(ms) == 0 {
			mv.status.SetText("No members yet. Tap Add member.")
		} else {
			mv.status.SetText("")
		}
	}
	mv.list.Refresh()
}

func (t *Treasurer) onShowArchived(on bool) {
	t.members.showArchived = on
	t.loadRegistry()
}

// askChama shows the chama form, pre-filled from existing when editing.
func (t *Treasurer) askChama(existing *client.Chama) {
	name := widget.NewEntry()
	name.SetPlaceHolder("Chama name")
	amount := widget.NewEntry()
	amount.SetPlaceHolder("e.g. 2000")
	title := "Set up chama"
	if existing != nil {
		title = "Edit chama"
		name.SetText(existing.Name)
		amount.SetText(contributionText(*existing))
	}
	items := []*widget.FormItem{
		widget.NewFormItem("Name", name),
		widget.NewFormItem("Monthly contribution (KES, optional)", amount),
	}
	dialog.ShowForm(title, "Save", "Cancel", items, func(ok bool) {
		if !ok {
			return
		}
		if strings.TrimSpace(name.Text) == "" {
			dialog.ShowInformation("Name needed", "Enter the chama name.", t.win)
			return
		}
		cents, err := parseKES(amount.Text)
		if err != nil {
			dialog.ShowInformation("Invalid amount", "Monthly contribution: "+err.Error()+", or leave it empty.", t.win)
			return
		}
		t.saveChama(name.Text, cents)
	}, t.win)
}

// saveChama creates or updates the chama, then reloads everything.
func (t *Treasurer) saveChama(name string, cents *int64) {
	b, err := t.backendFromPrefs()
	if err != nil {
		t.showError(err)
		return
	}
	name = strings.TrimSpace(name)
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		_, err := b.PutChama(ctx, name, cents)
		fyne.Do(func() {
			if err != nil {
				t.showError(err)
				return
			}
			t.refresh()
			t.members.status.SetText("Chama saved.")
		})
	})
}

func (t *Treasurer) askAddMember() {
	name := widget.NewEntry()
	name.SetPlaceHolder("Name as it appears on M-Pesa")
	dialog.ShowForm("Add member", "Add", "Cancel", []*widget.FormItem{widget.NewFormItem("Name", name)}, func(ok bool) {
		if ok {
			t.addMember(name.Text, false)
		}
	}, t.win)
}

// addMember adds a member. A duplicate-name rejection asks for confirmation
// and retries with allowDup.
func (t *Treasurer) addMember(name string, allowDup bool) {
	b, err := t.backendFromPrefs()
	if err != nil {
		t.showError(err)
		return
	}
	name = collapseSpaces(name)
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		m, err := b.CreateMember(ctx, name, allowDup)
		fyne.Do(func() {
			if !allowDup && isDuplicateName(err) {
				t.confirmDuplicate(name, "Add anyway?", func() { t.addMember(name, true) })
				return
			}
			if err != nil {
				t.showError(err)
				return
			}
			t.refresh()
			t.members.status.SetText("Added " + m.Name + ".")
		})
	})
}

// openMemberDialog offers Rename and Archive or Unarchive for m.
func (t *Treasurer) openMemberDialog(m client.Member) {
	var d dialog.Dialog
	rename := widget.NewButtonWithIcon("Rename", theme.DocumentCreateIcon(), func() {
		d.Hide()
		t.askRename(m)
	})
	label, icon := "Archive", theme.DeleteIcon()
	if m.Archived {
		label, icon = "Unarchive", theme.ContentUndoIcon()
	}
	archive := widget.NewButtonWithIcon(label, icon, func() {
		d.Hide()
		t.setArchived(m.ID, !m.Archived)
	})
	note := widget.NewLabel("Archived members keep their past payments but no longer match new ones.")
	note.Wrapping = fyne.TextWrapWord
	d = dialog.NewCustom(m.Name, "Close", container.NewVBox(rename, archive, note), t.win)
	d.Show()
}

func (t *Treasurer) askRename(m client.Member) {
	name := widget.NewEntry()
	name.SetText(m.Name)
	dialog.ShowForm("Rename member", "Save", "Cancel", []*widget.FormItem{widget.NewFormItem("Name", name)}, func(ok bool) {
		if ok {
			t.renameMember(m.ID, name.Text, false)
		}
	}, t.win)
}

// renameMember renames member id, asking for confirmation on a duplicate.
func (t *Treasurer) renameMember(id int64, name string, allowDup bool) {
	name = collapseSpaces(name)
	t.updateMember(id, &name, nil, allowDup, func() {
		t.confirmDuplicate(name, "Rename anyway?", func() { t.renameMember(id, name, true) })
	})
}

// setArchived archives or unarchives member id.
func (t *Treasurer) setArchived(id int64, archived bool) {
	t.updateMember(id, nil, &archived, false, nil)
}

func (t *Treasurer) updateMember(id int64, name *string, archived *bool, allowDup bool, onDuplicate func()) {
	b, err := t.backendFromPrefs()
	if err != nil {
		t.showError(err)
		return
	}
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		_, err := b.UpdateMember(ctx, id, name, archived, allowDup)
		fyne.Do(func() {
			if onDuplicate != nil && !allowDup && isDuplicateName(err) {
				onDuplicate()
				return
			}
			if err != nil {
				t.showError(err)
				return
			}
			t.refresh()
			t.members.status.SetText("Saved.")
		})
	})
}

func (t *Treasurer) confirmDuplicate(name, question string, onYes func()) {
	dialog.ShowConfirm("Same name", "Another member is called "+name+". "+question, func(ok bool) {
		if ok {
			onYes()
		}
	}, t.win)
}

// openLinkDialog lets the treasurer pick the member a payment belongs to.
func (t *Treasurer) openLinkDialog(p client.Payment) {
	mv := &t.members
	if mv.loaded && mv.chama == nil {
		t.showError(client.ErrChamaNotFound)
		return
	}
	opts := memberOptions(activeMembers(mv.items), p)
	sel := widget.NewSelect(optionLabels(opts), nil)
	sel.SetSelected(currentOption(opts, p))
	info := widget.NewLabel(p.Name + " · " + money.FormatKES(p.AmountCents) + "\n" + p.TransID)
	info.Wrapping = fyne.TextWrapWord
	dialog.ShowCustomConfirm("Whose payment is this?", "Save", "Cancel", container.NewVBox(info, sel), func(ok bool) {
		if !ok {
			return
		}
		o, found := findOption(opts, sel.Selected)
		if !found {
			return
		}
		t.applyLink(p.TransID, o)
	}, t.win)
}

// applyLink saves the link dialog choice, then reloads.
func (t *Treasurer) applyLink(transID string, o linkOption) {
	b, err := t.backendFromPrefs()
	if err != nil {
		t.showError(err)
		return
	}
	t.status.SetText("Saving…")
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		var err error
		if o.Clear {
			err = b.ClearLink(ctx, transID)
		} else {
			_, err = b.SetLink(ctx, transID, o.MemberID)
		}
		fyne.Do(func() {
			if err != nil {
				t.status.SetText(friendlyError(err).title)
				t.showError(err)
				return
			}
			t.status.SetText("Saved.")
			t.refresh()
		})
	})
}

func isDuplicateName(err error) bool {
	var ae *client.APIError
	return errors.As(err, &ae) && ae.Code == client.CodeDuplicateName
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
