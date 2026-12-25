package cli

// `transfer skill` and `reconcile skill`, run by the manage package.

import (
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
)

func transferSkill(c *Context, source manage.Locator, destinations []manage.Target) (manage.BatchView, error) {
	return manage.TransferSkill(skillEnv(c), source, destinations)
}

func previewReconcileSkill(c *Context, source manage.Locator, added, removed []model.AgentType) error {
	return manage.PreviewReconcileSkill(skillEnv(c), source, added, removed)
}

func reconcileSkill(c *Context, source manage.Locator, added, removed []model.AgentType, confirm bool) (manage.BatchView, error) {
	return manage.ReconcileSkill(skillEnv(c), source, added, removed, confirm)
}
