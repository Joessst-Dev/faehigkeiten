package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// toggleStar marks favourite, the skill of the list item, as a favourite, or
// unmarks it when it is one. It updates the item and returns a message for
// the user.
func toggleStar(screenEnv *env, list *pickList, item *pickItem, favourite config.Favourite) (string, error) {
	added := false
	err := commit(screenEnv, func(appConfig *config.Config) error {
		if !appConfig.RemoveFavourite(favourite.URL, favourite.Path) {
			added = appConfig.AddFavourite(favourite)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	item.Starred = added
	list.Refilter()
	if added {
		return "added " + favourite.Name + " to favourites", nil
	}
	return "removed " + favourite.Name + " from favourites", nil
}

// ---- favourite skills ----

type favouritesScreen struct {
	env  *env
	list *pickList
	msg  string
}

func newFavouritesScreen(screenEnv *env) *favouritesScreen {
	favourites := &favouritesScreen{env: screenEnv, list: newPickList(nil, false)}
	favourites.list.emptyMsg = "no favourites yet — press f on a skill to mark it"
	favourites.reload()
	return favourites
}

func (s *favouritesScreen) reload() {
	favourites := s.env.app.Config.FavouriteList()
	config.SortFavourites(favourites)
	items := make([]pickItem, 0, len(favourites))
	for _, favourite := range favourites {
		description := source.DisplayName(favourite.URL)
		if favourite.Path != "." { // not the repository root
			description += " • " + favourite.Path
		}
		items = append(items, pickItem{Title: favourite.Name, Desc: description, Value: favourite})
	}
	s.list.SetItems(items)
}

func (s *favouritesScreen) Init() tea.Cmd   { return nil }
func (s *favouritesScreen) Resume() tea.Cmd { s.reload(); return nil }
func (s *favouritesScreen) Title() string   { return "Favourite skills" }
func (s *favouritesScreen) Help() string {
	return "enter open • d/f remove • b add to bundle • / filter"
}

func (s *favouritesScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return pop
	case "d", "f":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		favourite := item.Value.(config.Favourite)
		err := commit(s.env, func(appConfig *config.Config) error {
			appConfig.RemoveFavourite(favourite.URL, favourite.Path)
			return nil
		})
		if err != nil {
			s.msg = err.Error()
			return nil
		}
		s.msg = "removed " + favourite.Name + " from favourites"
		s.reload()
	case "b":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		favourite := item.Value.(config.Favourite)
		bundleSkill := config.BundleSkill{Name: favourite.Name, URL: favourite.URL, Ref: favourite.Ref, Path: favourite.Path}
		return push(newBundlePicker(s.env, []config.BundleSkill{bundleSkill}, func(msg string) { s.msg = msg }))
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		favourite := item.Value.(config.Favourite)
		return push(newSkillsScreen(s.env, source.DisplayName(favourite.URL), favourite.URL, favourite.Ref, favourite.Path))
	}
	return nil
}

func (s *favouritesScreen) View() string { return listWithMsg(s.env, s.list, s.msg) }
