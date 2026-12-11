// Package ui builds the Chama treasurer screens with Fyne. Business logic
// lives in the Fyne-free packages (client, period, money, csvexport); this
// package only wires them to widgets.
package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"chama/app/internal/client"
	"chama/app/internal/csvexport"
	"chama/app/internal/period"
)

// DefaultBaseURL pre-fills the server address on first run.
// TODO: replace with the real Vercel deployment domain before release.
const DefaultBaseURL = "https://YOUR-VERCEL-DOMAIN.vercel.app"

// Preference keys. The token is stored in the app's private preferences.
const (
	prefBaseURL = "server_base_url"
	prefToken   = "api_token"
)

// Period selector options.
const (
	optThisMonth   = "This month"
	optLastMonth   = "Last month"
	optCustomMonth = "Custom month…"
	optCustomRange = "Custom range…"
)

// fetchTimeout bounds a whole fetch, on top of the client's HTTP timeout.
const fetchTimeout = client.Timeout + 5*time.Second

var errNotConfigured = errors.New("server address and token are not set")

// Fetcher loads a report for a period. *client.Client implements it.
type Fetcher interface {
	Fetch(ctx context.Context, p period.Period) (client.Report, error)
}

// FetcherFactory builds a Fetcher from the saved settings, validating them.
type FetcherFactory func(baseURL, token string) (Fetcher, error)

// NewClientFetcher is the production FetcherFactory.
func NewClientFetcher(baseURL, token string) (Fetcher, error) {
	c, err := client.NewClient(baseURL, token, nil)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Options holds injectable dependencies. Zero values get production defaults.
type Options struct {
	NewFetcher FetcherFactory
	Now        func() time.Time
	// Async runs network work off the UI goroutine. Defaults to `go fn()`.
	Async func(fn func())
}

// Treasurer is the app's main view. All fields are touched only on the
// Fyne UI goroutine; network results come back through fyne.Do.
type Treasurer struct {
	app  fyne.App
	win  fyne.Window
	opts Options

	tabs         *container.AppTabs
	paymentsTab  *container.TabItem
	totalsTab    *container.TabItem
	settingsTab  *container.TabItem
	periodSelect *widget.Select
	periodLabel  *widget.Label
	summary      *widget.Label
	totalsHeader *widget.Label
	status       *widget.Label
	paymentsList *widget.List
	totalsList   *widget.List
	baseURLEntry *widget.Entry
	tokenEntry   *widget.Entry

	choice    string        // selected period option
	custom    period.Period // set when choice is a custom option
	report    client.Report // last successful report
	rows      []client.Payment
	haveData  bool
	seq       int // increments per fetch so stale results are dropped
	reverting bool
}

// New builds the UI. Call Content for the window content and Start once the
// app is running.
func New(a fyne.App, w fyne.Window, opts Options) *Treasurer {
	if opts.NewFetcher == nil {
		opts.NewFetcher = NewClientFetcher
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Async == nil {
		opts.Async = func(fn func()) { go fn() }
	}
	t := &Treasurer{app: a, win: w, opts: opts, choice: optThisMonth}
	t.build()
	return t
}

// Content returns the root canvas object.
func (t *Treasurer) Content() fyne.CanvasObject { return t.tabs }

// Start loads the current period, or opens Settings on first run.
func (t *Treasurer) Start() { t.refresh() }

func (t *Treasurer) build() {
	t.periodSelect = widget.NewSelect([]string{optThisMonth, optLastMonth, optCustomMonth, optCustomRange}, nil)
	t.periodSelect.SetSelected(optThisMonth)
	t.periodSelect.OnChanged = t.onPeriodChanged

	refresh := widget.NewButtonWithIcon("Refresh", theme.ViewRefreshIcon(), t.refresh)
	export := widget.NewButtonWithIcon("Export", theme.DocumentSaveIcon(), t.export)

	t.periodLabel = widget.NewLabel("")
	t.summary = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	t.totalsHeader = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	t.status = widget.NewLabel("")
	t.status.Wrapping = fyne.TextWrapWord

	t.paymentsList = widget.NewList(
		func() int { return len(t.rows) },
		func() fyne.CanvasObject { return newTwoLineRow() },
		func(id widget.ListItemID, o fyne.CanvasObject) {
			row, ok := o.(*twoLineRow)
			if !ok || id < 0 || id >= len(t.rows) {
				return
			}
			name, amount, code, date := paymentRowText(t.rows[id])
			row.set(name, amount, code, date)
		},
	)
	t.paymentsList.OnSelected = func(id widget.ListItemID) { t.paymentsList.Unselect(id) }

	t.totalsList = widget.NewList(
		func() int { return len(t.report.ByPayer) },
		func() fyne.CanvasObject { return newTwoLineRow() },
		func(id widget.ListItemID, o fyne.CanvasObject) {
			row, ok := o.(*twoLineRow)
			if !ok || id < 0 || id >= len(t.report.ByPayer) {
				return
			}
			name, total, count := payerRowText(t.report.ByPayer[id])
			row.set(name, total, count, "")
		},
	)
	t.totalsList.OnSelected = func(id widget.ListItemID) { t.totalsList.Unselect(id) }

	toolbar := container.NewBorder(nil, nil, nil, container.NewHBox(refresh, export), t.periodSelect)
	paymentsTop := container.NewVBox(toolbar, t.periodLabel, t.summary, t.status)
	t.paymentsTab = container.NewTabItemWithIcon("Payments", theme.ListIcon(),
		container.NewBorder(paymentsTop, nil, nil, nil, t.paymentsList))
	t.totalsTab = container.NewTabItemWithIcon("Totals", theme.AccountIcon(),
		container.NewBorder(t.totalsHeader, nil, nil, nil, t.totalsList))
	t.settingsTab = container.NewTabItemWithIcon("Settings", theme.SettingsIcon(), t.buildSettings())

	t.tabs = container.NewAppTabs(t.paymentsTab, t.totalsTab, t.settingsTab)
}

func (t *Treasurer) buildSettings() fyne.CanvasObject {
	prefs := t.app.Preferences()
	t.baseURLEntry = widget.NewEntry()
	t.baseURLEntry.SetPlaceHolder("https://your-domain.vercel.app")
	t.baseURLEntry.SetText(prefs.StringWithFallback(prefBaseURL, DefaultBaseURL))

	t.tokenEntry = widget.NewPasswordEntry()
	t.tokenEntry.SetPlaceHolder("Treasurer token")
	t.tokenEntry.SetText(prefs.String(prefToken))

	save := widget.NewButtonWithIcon("Save", theme.DocumentSaveIcon(), t.saveSettings)
	save.Importance = widget.HighImportance
	testConn := widget.NewButtonWithIcon("Test connection", theme.ConfirmIcon(), t.testConnection)

	form := widget.NewForm(
		widget.NewFormItem("Server", t.baseURLEntry),
		widget.NewFormItem("Token", t.tokenEntry),
	)
	note := widget.NewLabel("The token is stored only on this device. Ask the chama admin if you do not have one.")
	note.Wrapping = fyne.TextWrapWord
	return container.NewVBox(form, container.NewHBox(layout.NewSpacer(), testConn, save), note)
}

// fetcherFromPrefs builds a Fetcher from saved settings.
func (t *Treasurer) fetcherFromPrefs() (Fetcher, error) {
	prefs := t.app.Preferences()
	return t.fetcherFor(prefs.String(prefBaseURL), prefs.String(prefToken))
}

func (t *Treasurer) fetcherFor(baseURL, token string) (Fetcher, error) {
	baseURL, token = strings.TrimSpace(baseURL), strings.TrimSpace(token)
	if baseURL == "" || baseURL == DefaultBaseURL || token == "" {
		return nil, errNotConfigured
	}
	return t.opts.NewFetcher(baseURL, token)
}

func (t *Treasurer) currentPeriod() period.Period {
	switch t.choice {
	case optLastMonth:
		return period.LastMonth(t.opts.Now())
	case optCustomMonth, optCustomRange:
		return t.custom
	default:
		return period.ThisMonth(t.opts.Now())
	}
}

func (t *Treasurer) onPeriodChanged(choice string) {
	if t.reverting {
		return
	}
	switch choice {
	case optThisMonth, optLastMonth:
		t.choice = choice
		t.refresh()
	case optCustomMonth:
		t.askCustomMonth()
	case optCustomRange:
		t.askCustomRange()
	}
}

// revertSelect puts the selector back to the last applied choice without
// triggering another fetch.
func (t *Treasurer) revertSelect() {
	t.reverting = true
	t.periodSelect.SetSelected(t.choice)
	t.reverting = false
}

func (t *Treasurer) askCustomMonth() {
	month := widget.NewEntry()
	month.SetPlaceHolder("YYYY-MM")
	month.SetText(period.ThisMonth(t.opts.Now()).From.Format(period.MonthLayout))
	items := []*widget.FormItem{widget.NewFormItem("Month", month)}
	dialog.ShowForm("Custom month", "Show", "Cancel", items, func(ok bool) {
		if !ok {
			t.revertSelect()
			return
		}
		p, err := period.CustomMonth(month.Text)
		if err != nil {
			dialog.ShowInformation("Invalid month", "Enter the month as YYYY-MM, for example 2026-12.", t.win)
			t.revertSelect()
			return
		}
		t.applyCustom(optCustomMonth, p)
	}, t.win)
}

func (t *Treasurer) askCustomRange() {
	this := period.ThisMonth(t.opts.Now())
	from := widget.NewEntry()
	from.SetPlaceHolder("YYYY-MM-DD")
	from.SetText(this.FromDate())
	to := widget.NewEntry()
	to.SetPlaceHolder("YYYY-MM-DD")
	to.SetText(t.opts.Now().In(period.EAT).Format(period.DateLayout))
	items := []*widget.FormItem{widget.NewFormItem("From", from), widget.NewFormItem("To", to)}
	dialog.ShowForm("Custom range", "Show", "Cancel", items, func(ok bool) {
		if !ok {
			t.revertSelect()
			return
		}
		p, err := period.CustomRange(from.Text, to.Text)
		if err != nil {
			dialog.ShowInformation("Invalid range", rangeHelp(err), t.win)
			t.revertSelect()
			return
		}
		t.applyCustom(optCustomRange, p)
	}, t.win)
}

func rangeHelp(err error) string {
	msg := strings.TrimPrefix(err.Error(), period.ErrInvalid.Error()+": ")
	return "Dates must be YYYY-MM-DD, at most " + fmt.Sprint(period.MaxRangeDays) + " days apart.\n\n" + msg
}

func (t *Treasurer) applyCustom(choice string, p period.Period) {
	t.choice = choice
	t.custom = p
	t.refresh()
}

// refresh fetches the current period in the background.
func (t *Treasurer) refresh() {
	f, err := t.fetcherFromPrefs()
	if err != nil {
		if errors.Is(err, errNotConfigured) {
			t.status.SetText("Enter the server address and token in Settings.")
			t.tabs.Select(t.settingsTab)
			return
		}
		t.showError(err)
		return
	}
	p := t.currentPeriod()
	t.seq++
	seq := t.seq
	t.periodLabel.SetText(p.Label())
	t.status.SetText("Loading…")
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		rep, err := f.Fetch(ctx, p)
		fyne.Do(func() { t.applyResult(seq, rep, err) })
	})
}

func (t *Treasurer) applyResult(seq int, rep client.Report, err error) {
	if seq != t.seq {
		return // a newer fetch has started; drop this result
	}
	if err != nil {
		// Clear the previous period's data so the view (and Export) never
		// shows old figures under the new period label.
		t.clearData()
		t.status.SetText(friendlyError(err).title)
		t.showError(err)
		return
	}
	t.report = rep
	t.rows = rep.NewestFirst()
	t.haveData = true
	t.summary.SetText(summaryText(rep))
	t.totalsHeader.SetText(summaryText(rep))
	if len(t.rows) == 0 {
		t.status.SetText("No payments in this period.")
	} else {
		t.status.SetText("")
	}
	t.paymentsList.Refresh()
	t.totalsList.Refresh()
}

// clearData empties the report, rows, summaries and lists.
func (t *Treasurer) clearData() {
	t.report = client.Report{}
	t.rows = nil
	t.haveData = false
	t.summary.SetText("")
	t.totalsHeader.SetText("")
	t.paymentsList.Refresh()
	t.totalsList.Refresh()
}

func (t *Treasurer) showError(err error) {
	f := friendlyError(err)
	dialog.ShowInformation(f.title, f.message, t.win)
	if f.toSettings {
		t.tabs.Select(t.settingsTab)
	}
}

func (t *Treasurer) saveSettings() {
	baseURL := strings.TrimSpace(t.baseURLEntry.Text)
	token := strings.TrimSpace(t.tokenEntry.Text)
	if _, err := t.fetcherFor(baseURL, token); err != nil {
		f := friendlyError(err)
		dialog.ShowInformation(f.title, f.message, t.win)
		return
	}
	prefs := t.app.Preferences()
	prefs.SetString(prefBaseURL, baseURL)
	prefs.SetString(prefToken, token)
	t.tabs.Select(t.paymentsTab)
	t.refresh()
}

// testConnection checks the entered (not necessarily saved) settings.
func (t *Treasurer) testConnection() {
	f, err := t.fetcherFor(t.baseURLEntry.Text, t.tokenEntry.Text)
	if err != nil {
		fr := friendlyError(err)
		dialog.ShowInformation(fr.title, fr.message, t.win)
		return
	}
	p := period.ThisMonth(t.opts.Now())
	t.opts.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		rep, err := f.Fetch(ctx, p)
		fyne.Do(func() {
			if err != nil {
				fr := friendlyError(err)
				dialog.ShowInformation(fr.title, fr.message, t.win)
				return
			}
			dialog.ShowInformation("Connected", "The server answered: "+countText(rep.Count)+" this month. Tap Save to keep these settings.", t.win)
		})
	})
}

func (t *Treasurer) export() {
	if !t.haveData {
		dialog.ShowInformation("Nothing to export", "Load payments first.", t.win)
		return
	}
	rep := t.report
	// On Android this callback runs on the platform UI thread, not the Fyne
	// event loop, so widget and dialog calls go through fyne.Do. File I/O
	// stays here, off the Fyne goroutine.
	d := dialog.NewFileSave(func(w fyne.URIWriteCloser, err error) {
		if err != nil {
			fyne.Do(func() {
				dialog.ShowError(fmt.Errorf("could not open the file: %w", err), t.win)
			})
			return
		}
		if w == nil {
			return // the user cancelled
		}
		name := w.URI().Name()
		if err := writeAndClose(w, rep); err != nil {
			fyne.Do(func() {
				dialog.ShowError(fmt.Errorf("export failed: %w", err), t.win)
			})
			return
		}
		fyne.Do(func() { t.status.SetText("Exported " + name) })
	}, t.win)
	d.SetFileName(csvexport.Filename(rep.From, rep.To))
	d.Show()
}

// writeAndClose writes rep as CSV and always closes w, reporting both errors.
func writeAndClose(w io.WriteCloser, rep client.Report) error {
	werr := csvexport.Write(w, rep)
	if cerr := w.Close(); cerr != nil {
		return errors.Join(werr, fmt.Errorf("close file: %w", cerr))
	}
	return werr
}
