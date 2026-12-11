package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// twoLineRow is a list row: bold title and value on top, detail and
// secondary detail underneath.
type twoLineRow struct {
	widget.BaseWidget
	title, value, detail, extra *widget.Label
}

func newTwoLineRow() *twoLineRow {
	r := &twoLineRow{
		title:  widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		value:  widget.NewLabelWithStyle("", fyne.TextAlignTrailing, fyne.TextStyle{Bold: true}),
		detail: widget.NewLabel(""),
		extra:  widget.NewLabelWithStyle("", fyne.TextAlignTrailing, fyne.TextStyle{}),
	}
	r.title.Truncation = fyne.TextTruncateEllipsis
	r.ExtendBaseWidget(r)
	return r
}

func (r *twoLineRow) set(title, value, detail, extra string) {
	r.title.SetText(title)
	r.value.SetText(value)
	r.detail.SetText(detail)
	r.extra.SetText(extra)
}

func (r *twoLineRow) CreateRenderer() fyne.WidgetRenderer {
	top := container.NewBorder(nil, nil, nil, r.value, r.title)
	bottom := container.NewBorder(nil, nil, nil, r.extra, r.detail)
	return widget.NewSimpleRenderer(container.NewVBox(top, bottom))
}
