// Package onboarding is the welcome dialog of the first run and the guided
// tours over the app.
package onboarding

// components/onboarding-controller.tsx and lib/onboarding.ts.

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// FirstRunWelcome has a window whose preferences never saw the welcome open
// it. Tests and screenshots of other pages turn it off.
var FirstRunWelcome = true

var controllers sync.Map // *page.Env -> *controller

type controller struct {
	e       *page.Env
	window  *ui.Context
	welcome *ui.Signal[bool]
	step    *ui.Signal[int]
	tour    *ui.Signal[*tour]
	// awaiting is the setup guide waiting for the first project.
	awaiting bool
	// waiting numbers the waits for an anchor: a newer command ends older ones.
	waiting int
}

// Mount shows the welcome and the tours of e's window. The window's view calls
// it where it shows the frame.
func Mount(e *page.Env) {
	c := &controller{
		e: e, window: ui.Current(), welcome: ui.NewSignal(false), step: ui.NewSignal(0), tour: ui.NewSignal[*tour](nil),
	}
	controllers.Store(e, c)
	ui.OnCleanup(func() {
		c.waiting++
		controllers.CompareAndDelete(e, c)
	})

	if FirstRunWelcome {
		progress, err := e.Store.OnboardingProgress()
		switch {
		case err != nil:
			c.failed(err)
		case !progress.HasSeenWelcome:
			c.welcome.Set(true)
		}
	}
	ui.Watch(c.welcome.Get, func(open, was bool) {
		if was && !open {
			c.step.Set(0)
			c.save(func(p *logic.OnboardingProgress) { p.HasSeenWelcome = true })
		}
	})

	known := ""
	ui.Watch(func() string {
		e.Version()
		var ids []string
		for _, p := range e.Projects() {
			ids = append(ids, p.ID)
		}
		return strings.Join(ids, "\n")
	}, func(now, _ string) {
		before := strings.Split(known, "\n")
		known = now
		if !c.awaiting || now == "" {
			return
		}
		for _, id := range strings.Split(now, "\n") {
			if !slices.Contains(before, id) {
				c.projectTour(id)
				return
			}
		}
	})

	c.welcomeDialog()
	kit.DynamicOn(c.tour.Get, func(t *tour) {
		if t != nil {
			c.overlay(t)
		}
	})
}

func controllerOf(e *page.Env) *controller {
	c, _ := controllers.Load(e)
	found, _ := c.(*controller)
	return found
}

// ShowWelcome is the settings panel's "show welcome".
func ShowWelcome(e *page.Env) {
	if c := controllerOf(e); c != nil {
		c.close()
		c.step.Set(0)
		c.welcome.Set(true)
	}
}

// StartProductTour is the settings panel's "replay the app tour".
func StartProductTour(e *page.Env) {
	if c := controllerOf(e); c != nil {
		c.productTour()
	}
}

// StartProjectTour is the settings panel's "replay the project tour": without
// a project it asks for the first one.
func StartProjectTour(e *page.Env) {
	if c := controllerOf(e); c != nil {
		c.projectTour("")
	}
}

func (c *controller) failed(err error) {
	c.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: c.e.T.T("errorBoundaryTitle"), Description: err.Error()})
}

// save changes the stored progress; a failure to read or write it is told.
func (c *controller) save(change func(*logic.OnboardingProgress)) {
	progress, err := c.e.Store.OnboardingProgress()
	if err == nil {
		change(&progress)
		err = c.e.Store.SaveOnboardingProgress(progress)
	}
	if err != nil {
		c.failed(err)
	}
}

// close ends the welcome, the tour and whatever waits to start one. The wait
// for the first project stays: only starting a tour ends it.
func (c *controller) close() {
	c.waiting++
	c.welcome.Set(false)
	c.tour.Set(nil)
}

const (
	anchorWait  = 5 * time.Second
	anchorCheck = 80 * time.Millisecond
)

// when runs then once the anchor id is on screen, giving up after anchorWait.
func (c *controller) when(id string, then func()) {
	c.waiting++
	wait, deadline := c.waiting, c.window.Now().Add(anchorWait)
	var check func()
	check = func() {
		if wait != c.waiting {
			return
		}
		if el, ok := page.Anchored(c.e, id); ok && el.Bounds().W > 0 {
			then()
			return
		}
		if c.window.Now().After(deadline) {
			// React gives up silently, as if the button did nothing.
			c.e.Toast(kit.ToastOptions{Status: kit.StatusWarning, Title: c.e.T.T("errorBoundaryTitle")})
			return
		}
		c.window.After(anchorCheck, check)
	}
	c.window.After(0, check)
}

func (c *controller) productTour() {
	c.close()
	c.awaiting = false
	c.e.Go("/mcp")
	c.when("sidebar", func() {
		t := c.e.T
		steps := []step{
			{"sidebar", t.T("onboardingSidebarTitle"), t.T("onboardingSidebarDescription"), ui.SideRight, start},
			{"nav-mcp", t.T("onboardingMcpTitle"), t.T("onboardingMcpDescription"), ui.SideRight, center},
			{"nav-skills", t.T("onboardingSkillsTitle"), t.T("onboardingSkillsDescription"), ui.SideRight, center},
			{"nav-settings", t.T("onboardingSettingsTitle"), t.T("onboardingSettingsDescription"), ui.SideRight, center},
		}
		// A page hidden from the sidebar has no step.
		steps = slices.DeleteFunc(steps, func(s step) bool {
			_, ok := page.Anchored(c.e, s.anchor)
			return !ok
		})
		c.tour.Set(c.newTour(steps, t.T("onboardingContinue"), shadeTour, func() {
			c.save(func(p *logic.OnboardingProgress) { p.HasSeenWelcome, p.CompletedTours.ProductMap = true, true })
			c.projectTour("")
		}))
	})
}

// projectTour walks through the project id, the first one when "".
func (c *controller) projectTour(id string) {
	c.close()
	projects := c.e.Projects()
	if id == "" {
		if len(projects) == 0 {
			c.setupGuide()
			return
		}
		id = projects[0].ID
	}
	c.awaiting = false
	c.e.Go("/projects/" + id)
	c.when("project-resources", func() {
		t := c.e.T
		c.tour.Set(c.newTour([]step{
			{"project-resources", t.T("onboardingProjectResourcesTitle"), t.T("onboardingProjectResourcesDescription"), ui.SideRight, start},
			{"project-search", t.T("onboardingProjectSearchTitle"), t.T("onboardingProjectSearchDescription"), ui.SideRight, start},
			{"project-add-resource", t.T("onboardingProjectAddTitle"), t.T("onboardingProjectAddDescription"), ui.SideBottom, end},
			{"project-detail-panel", t.T("onboardingProjectDetailTitle"), t.T("onboardingProjectDetailDescription"), ui.SideLeft, start},
			{"project-multi-select", t.T("onboardingProjectBulkTitle"), t.T("onboardingProjectBulkDescription"), ui.SideBottom, end},
		}, t.T("onboardingFinish"), shadeTour, func() {
			c.save(func(p *logic.OnboardingProgress) { p.HasSeenWelcome, p.CompletedTours.ProjectWorkflow = true, true })
		}))
	})
}

// setupGuide points at the button adding a project, and goes on to the project
// tour once there is one.
func (c *controller) setupGuide() {
	c.awaiting = true
	c.when("project-add", func() {
		t := c.e.T
		tour := c.newTour([]step{
			{"project-add", t.T("onboardingProjectSetupTitle"), t.T("onboardingProjectSetupDescription"), ui.SideRight, start},
		}, t.T("done"), shadeSetup, nil)
		tour.plain = true
		c.tour.Set(tour)
	})
}
