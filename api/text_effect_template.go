package api

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"sealchat/service"
)

func bindTextEffectTemplateRoutes(group fiber.Router) {
	for _, prefix := range []string{"/admin/text-effect-templates", "/worlds/:worldId/text-effect-templates"} {
		group.Get(prefix, textEffectTemplateList)
		group.Post(prefix, textEffectTemplateCreate)
		group.Post(prefix+"/reorder", textEffectTemplateReorder)
		group.Post(prefix+"/import", textEffectTemplateImport)
		group.Patch(prefix+"/:id", textEffectTemplateUpdate)
		group.Delete(prefix+"/:id", textEffectTemplateDelete)
	}
}

func textEffectTemplateError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, service.ErrUICustomizationLimit):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": "同一作用域最多 100 个文字特效模板"})
	case errors.Is(err, service.ErrUICustomizationDenied):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权访问文字特效模板"})
	case errors.Is(err, service.ErrUICustomizationNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "文字特效模板不存在"})
	}
	return uiCustomizationError(c, err)
}

func textEffectTemplateList(c *fiber.Ctx) error {
	items, err := service.ListTextEffectTemplates(uiCustomizationScope(c), getCurUser(c).ID)
	if err != nil {
		return textEffectTemplateError(c, err)
	}
	policy := uiCustomizationPolicy()
	return c.JSON(fiber.Map{"templates": items, "policy": fiber.Map{
		"allowWorldCss": policy.AllowWorldCSS, "allowWorldJs": policy.AllowWorldJS, "maxCodeSizeKB": policy.MaxCodeSizeKB,
	}})
}

func textEffectTemplateCreate(c *fiber.Ctx) error {
	var input service.TextEffectTemplatePatch
	if err := c.BodyParser(&input); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "请求参数解析失败"})
	}
	item, err := service.CreateTextEffectTemplate(uiCustomizationScope(c), getCurUser(c).ID, input, uiCustomizationPolicy())
	if err != nil {
		return textEffectTemplateError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(item)
}

func textEffectTemplateUpdate(c *fiber.Ctx) error {
	var input service.TextEffectTemplatePatch
	if err := c.BodyParser(&input); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "请求参数解析失败"})
	}
	item, err := service.UpdateTextEffectTemplate(uiCustomizationScope(c), getCurUser(c).ID, uiCustomizationParam(c, "id"), input, uiCustomizationPolicy())
	if err != nil {
		return textEffectTemplateError(c, err)
	}
	return c.JSON(item)
}

func textEffectTemplateDelete(c *fiber.Ctx) error {
	if err := service.DeleteTextEffectTemplate(uiCustomizationScope(c), getCurUser(c).ID, uiCustomizationParam(c, "id")); err != nil {
		return textEffectTemplateError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func textEffectTemplateReorder(c *fiber.Ctx) error {
	var input struct {
		IDs []string `json:"ids"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "请求参数解析失败"})
	}
	if err := service.ReorderTextEffectTemplates(uiCustomizationScope(c), getCurUser(c).ID, input.IDs); err != nil {
		return textEffectTemplateError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func textEffectTemplateImport(c *fiber.Ctx) error {
	items, err := service.ImportTextEffectTemplates(uiCustomizationScope(c), getCurUser(c).ID, c.Body(), uiCustomizationPolicy())
	if err != nil {
		return textEffectTemplateError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"templates": items})
}

func textEffectTemplateRuntime(c *fiber.Ctx) error {
	actorID := ""
	if user := getCurUser(c); user != nil {
		actorID = user.ID
	}
	result, err := service.ResolveTextEffectTemplates(service.UICustomizationContext{
		Surface: service.UISurface(c.Query("surface")), WorldID: c.Query("worldId"), ChannelID: c.Query("channelId"), Slug: c.Query("slug"),
	}, actorID, uiCustomizationPolicy())
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if err != nil {
		return textEffectTemplateError(c, err)
	}
	return c.JSON(result)
}
