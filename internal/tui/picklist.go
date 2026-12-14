package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// pickItem is a row in a pickList.
type pickItem struct {
	Title    string
	Desc     string
	Badge    string
	Checked  bool
	Disabled bool
	// NoCheck renders this row of a multi-select list without a checkbox,
	// like a row of a single-select list.
	NoCheck bool
	// Starred marks a favourite skill.
	Starred bool
	Value   any
}

// pickList is a scrollable, filterable list with optional checkboxes.
type pickList struct {
	items          []pickItem
	visible        []int
	cursor         int
	offset         int
	multi          bool
	filter         textinput.Model
	editing        bool
	emptyMsg       string
	favouritesOnly bool // show only starred items
}

func newPickList(items []pickItem, multi bool) *pickList {
	filterInput := newInput()
	filterInput.Prompt = "/ "
	filterInput.Placeholder = "filter"
	list := &pickList{multi: multi, filter: filterInput, emptyMsg: "nothing here"}
	list.SetItems(items)
	return list
}

// SetItems replaces the items, keeping the filter.
func (l *pickList) SetItems(items []pickItem) {
	l.items = items
	l.applyFilter()
}

func (l *pickList) applyFilter() {
	query := strings.ToLower(strings.TrimSpace(l.filter.Value()))
	l.visible = l.visible[:0]
	for i, item := range l.items {
		if l.favouritesOnly && !item.Starred {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(item.Title+" "+item.Desc+" "+item.Badge), query) {
			l.visible = append(l.visible, i)
		}
	}
	if l.cursor >= len(l.visible) {
		l.cursor = max(0, len(l.visible)-1)
	}
	l.offset = 0
}

// Refilter applies the filter again after items changed in place.
// The cursor stays on its item while that is visible.
func (l *pickList) Refilter() {
	currentIndex := -1
	if len(l.visible) > 0 {
		currentIndex = l.visible[l.cursor]
	}
	l.applyFilter()
	if visibleIndex := slices.Index(l.visible, currentIndex); visibleIndex >= 0 {
		l.cursor = visibleIndex
	}
}

// FavouritesOnly reports whether the list shows only starred items.
func (l *pickList) FavouritesOnly() bool { return l.favouritesOnly }

// SetFavouritesOnly shows only starred items, or all items again.
func (l *pickList) SetFavouritesOnly(only bool) {
	l.favouritesOnly = only
	l.Refilter()
}

// Current returns the item under the cursor.
func (l *pickList) Current() (*pickItem, bool) {
	if len(l.visible) == 0 {
		return nil, false
	}
	return &l.items[l.visible[l.cursor]], true
}

// Checked returns all checked items.
func (l *pickList) Checked() []pickItem {
	var out []pickItem
	for _, item := range l.items {
		if item.selected() {
			out = append(out, item)
		}
	}
	return out
}

func (it pickItem) selected() bool { return it.Checked && it.checkable() }

// checkable reports whether the item can be checked.
func (it pickItem) checkable() bool { return !it.Disabled && !it.NoCheck }

// SetVisibleChecked checks or unchecks all checkable items the filter shows.
func (l *pickList) SetVisibleChecked(checked bool) {
	for _, i := range l.visible {
		if l.items[i].checkable() {
			l.items[i].Checked = checked
		}
	}
}

// HiddenChecked counts the checked items the filter hides.
func (l *pickList) HiddenChecked() int {
	count := 0
	for _, item := range l.items {
		if item.selected() {
			count++
		}
	}
	for _, i := range l.visible {
		if l.items[i].selected() {
			count--
		}
	}
	return count
}

// Focus moves the cursor to the first item for which matches reports true.
func (l *pickList) Focus(matches func(pickItem) bool) {
	for visibleIndex, i := range l.visible {
		if matches(l.items[i]) {
			l.cursor = visibleIndex
			return
		}
	}
}

// Update handles navigation keys and reports whether the key was consumed.
func (l *pickList) Update(msg tea.KeyMsg) (bool, tea.Cmd) {
	// While filtering, up and down still navigate.
	if l.editing && msg.String() != "up" && msg.String() != "down" {
		return l.updateFilter(msg)
	}
	switch msg.String() {
	case "up", "k":
		if l.cursor > 0 {
			l.cursor--
		}
	case "down", "j":
		if l.cursor < len(l.visible)-1 {
			l.cursor++
		}
	case "pgup":
		l.cursor = max(0, l.cursor-10)
	case "pgdown":
		l.cursor = min(max(0, len(l.visible)-1), l.cursor+10)
	case "home", "g":
		l.cursor = 0
	case "end", "G":
		l.cursor = max(0, len(l.visible)-1)
	case "/":
		l.editing = true
		return true, l.filter.Focus()
	case " ", "x":
		if !l.multi {
			return false, nil
		}
		if item, ok := l.Current(); ok && item.checkable() {
			item.Checked = !item.Checked
		}
	case "a":
		if !l.multi {
			return false, nil
		}
		l.SetVisibleChecked(!l.allVisibleChecked())
	case "esc":
		if l.filter.Value() != "" {
			l.filter.SetValue("")
			l.applyFilter()
			return true, nil
		}
		return false, nil
	default:
		return false, nil
	}
	return true, nil
}

// updateFilter handles a key while the filter is edited: enter keeps the
// filter, esc clears it, and any other key edits it.
func (l *pickList) updateFilter(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "enter":
		l.editing = false
		l.filter.Blur()
		return true, nil
	case "esc":
		l.editing = false
		l.filter.Blur()
		l.filter.SetValue("")
		l.applyFilter()
		return true, nil
	}
	var cmd tea.Cmd
	l.filter, cmd = l.filter.Update(msg)
	l.applyFilter()
	return true, cmd
}

// allVisibleChecked reports whether every checkable item the filter shows is
// checked.
func (l *pickList) allVisibleChecked() bool {
	for _, i := range l.visible {
		if l.items[i].checkable() && !l.items[i].Checked {
			return false
		}
	}
	return true
}

var (
	cursorStyle   = lipgloss.NewStyle().Foreground(accent).Bold(true)
	disabledStyle = lipgloss.NewStyle().Foreground(subtle).Faint(true)
	badgeStyle    = lipgloss.NewStyle().Foreground(warnColor)
	starStyle     = lipgloss.NewStyle().Foreground(warnColor)
)

// star prefixes favourite skills.
const star = "★ "

// View renders the list in at most height lines and width columns.
func (l *pickList) View(width, height int) string {
	var builder strings.Builder
	if l.favouritesOnly {
		builder.WriteString(starStyle.Render(star + "favourites only"))
		builder.WriteString("\n")
		height--
	}
	if l.editing || l.filter.Value() != "" {
		builder.WriteString(l.filter.View())
		builder.WriteString("\n")
		height--
	}
	if len(l.visible) == 0 {
		msg := l.emptyMsg
		if l.favouritesOnly && len(l.items) > 0 {
			msg = "no favourites here — press f to mark one"
		}
		builder.WriteString(subtleStyle.Render(msg))
		return builder.String()
	}
	rowsPerItem := 2
	rows := max(1, height/rowsPerItem)
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+rows {
		l.offset = l.cursor - rows + 1
	}
	end := min(len(l.visible), l.offset+rows)
	for visibleIndex := l.offset; visibleIndex < end; visibleIndex++ {
		builder.WriteString(l.viewRow(l.items[l.visible[visibleIndex]], visibleIndex == l.cursor, width))
		builder.WriteString("\n")
	}
	if len(l.visible) > rows {
		builder.WriteString(subtleStyle.Render(fmt.Sprintf("  %d/%d", l.cursor+1, len(l.visible))))
	}
	return strings.TrimRight(builder.String(), "\n")
}

// viewRow renders item in two lines: its title, highlighted when it is under
// the cursor, and its description, cut to fit width.
func (l *pickList) viewRow(item pickItem, underCursor bool, width int) string {
	prefix := "  "
	if underCursor {
		prefix = cursorStyle.Render("› ")
	}
	box := ""
	if l.multi && !item.NoCheck {
		box = "[ ] "
		if item.Checked {
			box = "[x] "
		}
	}
	title := item.Title
	switch {
	case item.Disabled:
		title = disabledStyle.Render(title)
	case underCursor:
		title = cursorStyle.Render(title)
	}
	if item.Starred {
		title = starStyle.Render(star) + title
	}
	line := prefix + box + title
	if item.Badge != "" {
		line += " " + badgeStyle.Render(item.Badge)
	}
	description := strings.Join(strings.Fields(item.Desc), " ")
	if descriptionWidth := width - 6; descriptionWidth > 10 && len([]rune(description)) > descriptionWidth {
		description = string([]rune(description)[:descriptionWidth-1]) + "…"
	}
	return line + "\n    " + subtleStyle.Render(description)
}

// cursorMode is the cursor mode for text inputs; tests use a static cursor.
var cursorMode = cursor.CursorBlink

func newInput() textinput.Model {
	input := textinput.New()
	input.Cursor.SetMode(cursorMode)
	return input
}
