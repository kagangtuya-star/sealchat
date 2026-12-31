package service

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"sealchat/model"
)

// 布局增量编辑与导入导出引擎：镜像 ui/src/features/channel-workbench/layout.ts 与
// transfer.ts 的纯函数语义，供 MCP 等非浏览器调用方原子地编辑布局。
// 所有步骤在内存中执行，每步之后都经 normalizeChannelWorkbenchLayout 校验，
// 最终仍以 ChannelWorkbenchLayoutCompareAndSet 单次 CAS 落库。

const (
	ChannelWorkbenchTransferKind    = "sealchat.workbench"
	ChannelWorkbenchTransferVersion = 1

	channelWorkbenchMaxPatchSteps   = 64
	channelWorkbenchMaxDocNameRunes = 80
)

// ChannelWorkbenchPatchStepError locates a failed step; errors.As still reaches
// the wrapped *ChannelWorkbenchValidationError.
type ChannelWorkbenchPatchStepError struct {
	StepIndex int
	Op        string
	Err       error
}

func (e *ChannelWorkbenchPatchStepError) Error() string {
	return fmt.Sprintf("workbench step %d (%s): %v", e.StepIndex, e.Op, e.Err)
}
func (e *ChannelWorkbenchPatchStepError) Unwrap() error { return e.Err }

// ChannelWorkbenchPatchRect 允许部分字段：panel.add 只给 w/h 时自动找空位，
// 同时给出 x/y 时按指定位置放置；panel.update 只覆盖提交的字段。
type ChannelWorkbenchPatchRect struct {
	X *int `json:"x,omitempty"`
	Y *int `json:"y,omitempty"`
	W *int `json:"w,omitempty"`
	H *int `json:"h,omitempty"`
}

// ChannelWorkbenchPatchStep 是一次增量编辑；只有提交的指针字段会被修改。
type ChannelWorkbenchPatchStep struct {
	Op string `json:"op" jsonschema:"grid.update | settings.update | panel.add | panel.update | panel.remove | panel.reorder | layout.auto_arrange | layout.sort_mobile_by_desktop"`

	Columns *int `json:"columns,omitempty" jsonschema:"grid.update：12 或 24，按比例缩放面板"`
	Rows    *int `json:"rows,omitempty" jsonschema:"grid.update：4-60，不能小于桌面面板占用的最低行"`
	Gap     *int `json:"gap,omitempty" jsonschema:"grid.update：0-32"`

	MobileMode              *string `json:"mobileMode,omitempty" jsonschema:"settings.update：空 | tabs | stack"`
	PanelStyle              *string `json:"panelStyle,omitempty" jsonschema:"settings.update：空 | flat | outlined | glass"`
	MinimalActionsPlacement *string `json:"minimalActionsPlacement,omitempty" jsonschema:"settings.update：空 | inside | outside"`
	Accent                  *string `json:"accent,omitempty" jsonschema:"settings.update：#RRGGBB，空字符串清除"`

	ID              string                     `json:"id,omitempty" jsonschema:"panel.add：可选面板 ID，省略自动生成"`
	PanelID         string                     `json:"panelId,omitempty" jsonschema:"panel.update / panel.remove 的目标面板"`
	Title           *string                    `json:"title,omitempty"`
	Rect            *ChannelWorkbenchPatchRect `json:"rect,omitempty"`
	Source          *ChannelWorkbenchSource    `json:"source,omitempty" jsonschema:"panel.add 必填；panel.update 时整体替换"`
	HiddenByDefault *bool                      `json:"hiddenByDefault,omitempty"`
	Chrome          *string                    `json:"chrome,omitempty" jsonschema:"空/default | minimal | frameless；panel.add 省略时嵌入网页和频道控件用 frameless，其他用 minimal"`
	Presentation    *model.WebPresentation     `json:"presentation,omitempty" jsonschema:"网页呈现： background=default|transparent、bleedPercent=0..100（标准外观裁剪在面板内，minimal/frameless 可延伸到布局区域边缘）、interaction=interactive|display；整体替换，{} 恢复默认；外观用 chrome"`
	Devices         *string                    `json:"devices,omitempty" jsonschema:"空/both | desktop | mobile"`
	MobileSize      *string                    `json:"mobileSize,omitempty" jsonschema:"空/medium | compact | tall | fill"`

	PanelIDs []string `json:"panelIds,omitempty" jsonschema:"panel.reorder：全部面板 ID 的新顺序"`
}

// ChannelWorkbenchPanelBinding 在导入文档时覆盖指定面板的资源绑定。
type ChannelWorkbenchPanelBinding struct {
	ResourceID *string `json:"resourceId,omitempty"`
	ChannelID  *string `json:"channelId,omitempty"`
	Label      *string `json:"label,omitempty"`
	URL        *string `json:"url,omitempty"`
	Title      *string `json:"title,omitempty"`
}

type ChannelWorkbenchTransferSource struct {
	WorldID     string `json:"worldId,omitempty"`
	ChannelID   string `json:"channelId,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
}

// ChannelWorkbenchTransferDocument 与前端 WorkbenchTransferDocument 同构。
type ChannelWorkbenchTransferDocument struct {
	Kind       string                          `json:"kind"`
	Version    int                             `json:"version"`
	ExportType string                          `json:"exportType"`
	ExportedAt string                          `json:"exportedAt"`
	Name       string                          `json:"name,omitempty"`
	Source     *ChannelWorkbenchTransferSource `json:"source,omitempty"`
	Layout     ChannelWorkbenchLayout          `json:"layout"`
}

type ChannelWorkbenchPreset struct {
	ID          string                           `json:"id"`
	Name        string                           `json:"name"`
	Description string                           `json:"description"`
	Document    ChannelWorkbenchTransferDocument `json:"document"`
}

// ---------------------------------------------------------------------------
// 网格纯函数（对应 layout.ts）

func cloneChannelWorkbenchLayout(layout ChannelWorkbenchLayout) ChannelWorkbenchLayout {
	out := layout
	out.Panels = append([]ChannelWorkbenchPanel{}, layout.Panels...)
	return out
}

func channelWorkbenchClamp(value, min, max int) int {
	if max < min {
		max = min
	}
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

// channelWorkbenchRound mirrors JavaScript Math.round for the non-negative values used here.
func channelWorkbenchRound(value float64) int {
	return int(math.Floor(value + 0.5))
}

func channelWorkbenchRectsOverlap(a, b ChannelWorkbenchRect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func channelWorkbenchFitsGrid(rect ChannelWorkbenchRect, grid ChannelWorkbenchGrid) bool {
	return rect.X >= 0 && rect.Y >= 0 && rect.W >= 1 && rect.H >= 1 && rect.X+rect.W <= grid.Columns && rect.Y+rect.H <= grid.Rows
}

func channelWorkbenchCollides(rect ChannelWorkbenchRect, panels []ChannelWorkbenchPanel, ignoreID string) bool {
	for _, panel := range panels {
		if panel.ID != ignoreID && channelWorkbenchPanelOccupiesGrid(panel) && channelWorkbenchRectsOverlap(rect, panel.Rect) {
			return true
		}
	}
	return false
}

func channelWorkbenchHasGridOverlap(panels []ChannelWorkbenchPanel) bool {
	for i, panel := range panels {
		if !channelWorkbenchPanelOccupiesGrid(panel) {
			continue
		}
		for _, other := range panels[i+1:] {
			if channelWorkbenchPanelOccupiesGrid(other) && channelWorkbenchRectsOverlap(panel.Rect, other.Rect) {
				return true
			}
		}
	}
	return false
}

func channelWorkbenchClampRect(rect ChannelWorkbenchRect, grid ChannelWorkbenchGrid) ChannelWorkbenchRect {
	w := channelWorkbenchClamp(rect.W, 1, grid.Columns)
	h := channelWorkbenchClamp(rect.H, 1, grid.Rows)
	return ChannelWorkbenchRect{
		X: channelWorkbenchClamp(rect.X, 0, grid.Columns-w),
		Y: channelWorkbenchClamp(rect.Y, 0, grid.Rows-h),
		W: w,
		H: h,
	}
}

// channelWorkbenchFindFreeRect is the first-fit scan used by the editor (top→bottom, left→right).
func channelWorkbenchFindFreeRect(grid ChannelWorkbenchGrid, panels []ChannelWorkbenchPanel, w, h int, ignoreID string) (ChannelWorkbenchRect, bool) {
	width := channelWorkbenchClamp(w, 1, grid.Columns)
	height := channelWorkbenchClamp(h, 1, grid.Rows)
	for y := 0; y+height <= grid.Rows; y++ {
		for x := 0; x+width <= grid.Columns; x++ {
			rect := ChannelWorkbenchRect{X: x, Y: y, W: width, H: height}
			if !channelWorkbenchCollides(rect, panels, ignoreID) {
				return rect, true
			}
		}
	}
	return ChannelWorkbenchRect{}, false
}

func channelWorkbenchDefaultPanelSize(grid ChannelWorkbenchGrid, sourceType string) (int, int) {
	unit := float64(grid.Columns) / 24
	width, height := 8, 6
	switch sourceType {
	case "chat":
		width = 6
	case "theater":
		width, height = 12, 7
	}
	w := channelWorkbenchRound(float64(width) * unit)
	if w < 1 {
		w = 1
	}
	if height > grid.Rows {
		height = grid.Rows
	}
	return w, height
}

// channelWorkbenchPlacePanel mirrors addWorkbenchPanel: free spot, then half size, then grow rows.
// It may grow layout.Grid.Rows and returns false when the panel cannot fit within 60 rows.
func channelWorkbenchPlacePanel(layout *ChannelWorkbenchLayout, w, h int) (ChannelWorkbenchRect, bool) {
	rect, ok := channelWorkbenchFindFreeRect(layout.Grid, layout.Panels, w, h, "")
	if !ok {
		halfW := int(math.Max(1, math.Ceil(float64(w)/2)))
		halfH := int(math.Max(1, math.Ceil(float64(h)/2)))
		rect, ok = channelWorkbenchFindFreeRect(layout.Grid, layout.Panels, halfW, halfH, "")
	}
	for !ok && layout.Grid.Rows < channelWorkbenchMaxRows {
		layout.Grid.Rows = int(math.Min(channelWorkbenchMaxRows, float64(layout.Grid.Rows+h)))
		rect, ok = channelWorkbenchFindFreeRect(layout.Grid, layout.Panels, w, h, "")
	}
	return rect, ok
}

func channelWorkbenchAutoArrange(layout ChannelWorkbenchLayout) ChannelWorkbenchLayout {
	next := cloneChannelWorkbenchLayout(layout)
	order := []int{}
	for index, panel := range next.Panels {
		if channelWorkbenchPanelOccupiesGrid(panel) {
			order = append(order, index)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := next.Panels[order[i]].Rect, next.Panels[order[j]].Rect
		if a.Y != b.Y {
			return a.Y < b.Y
		}
		return a.X < b.X
	})
	placed := []ChannelWorkbenchPanel{}
	for _, index := range order {
		panel := &next.Panels[index]
		rect, ok := channelWorkbenchFindFreeRect(next.Grid, placed, panel.Rect.W, panel.Rect.H, "")
		for !ok && next.Grid.Rows < channelWorkbenchMaxRows {
			next.Grid.Rows++
			rect, ok = channelWorkbenchFindFreeRect(next.Grid, placed, panel.Rect.W, panel.Rect.H, "")
		}
		if !ok {
			rect = ChannelWorkbenchRect{X: 0, Y: 0, W: panel.Rect.W, H: panel.Rect.H}
		}
		panel.Rect = rect
		placed = append(placed, *panel)
	}
	// 保留数组顺序（移动端标签页顺序），只改坐标；仅手机面板不参与。
	return next
}

func channelWorkbenchChangeColumns(layout ChannelWorkbenchLayout, columns int) ChannelWorkbenchLayout {
	if layout.Grid.Columns == columns {
		return layout
	}
	ratio := float64(columns) / float64(layout.Grid.Columns)
	next := cloneChannelWorkbenchLayout(layout)
	next.Grid.Columns = columns
	for index := range next.Panels {
		rect := next.Panels[index].Rect
		w := channelWorkbenchClamp(channelWorkbenchRound(float64(rect.W)*ratio), 1, columns)
		rect.X = channelWorkbenchClamp(channelWorkbenchRound(float64(rect.X)*ratio), 0, columns-w)
		rect.W = w
		next.Panels[index].Rect = rect
	}
	if channelWorkbenchHasGridOverlap(next.Panels) {
		return channelWorkbenchAutoArrange(next)
	}
	return next
}

func channelWorkbenchMinimumRows(layout ChannelWorkbenchLayout) int {
	rows := channelWorkbenchMinRows
	for _, panel := range layout.Panels {
		if channelWorkbenchPanelOccupiesGrid(panel) && panel.Rect.Y+panel.Rect.H > rows {
			rows = panel.Rect.Y + panel.Rect.H
		}
	}
	return rows
}

func channelWorkbenchSortByDesktopOrder(layout ChannelWorkbenchLayout) ChannelWorkbenchLayout {
	grid := []ChannelWorkbenchPanel{}
	for _, panel := range layout.Panels {
		if channelWorkbenchPanelOccupiesGrid(panel) {
			grid = append(grid, panel)
		}
	}
	sort.SliceStable(grid, func(i, j int) bool {
		if grid[i].Rect.Y != grid[j].Rect.Y {
			return grid[i].Rect.Y < grid[j].Rect.Y
		}
		return grid[i].Rect.X < grid[j].Rect.X
	})
	next := cloneChannelWorkbenchLayout(layout)
	cursor := 0
	for index, panel := range next.Panels {
		if channelWorkbenchPanelOccupiesGrid(panel) {
			next.Panels[index] = grid[cursor]
			cursor++
		}
	}
	return next
}

func channelWorkbenchPanelIndex(layout ChannelWorkbenchLayout, id string) int {
	id = strings.TrimSpace(id)
	for index, panel := range layout.Panels {
		if panel.ID == id {
			return index
		}
	}
	return -1
}

const channelWorkbenchIDAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

func channelWorkbenchNextPanelID(layout ChannelWorkbenchLayout) string {
	used := make(map[string]bool, len(layout.Panels))
	for _, panel := range layout.Panels {
		used[panel.ID] = true
	}
	for attempt := 0; attempt < 64; attempt++ {
		suffix := make([]byte, 6)
		for i := range suffix {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(channelWorkbenchIDAlphabet))))
			if err != nil {
				break
			}
			suffix[i] = channelWorkbenchIDAlphabet[n.Int64()]
		}
		id := "p-" + string(suffix)
		if channelWorkbenchPanelIDPattern.MatchString(id) && !used[id] {
			return id
		}
	}
	fallback := len(used)
	for used[fmt.Sprintf("p-%d", fallback)] {
		fallback++
	}
	return fmt.Sprintf("p-%d", fallback)
}

func channelWorkbenchMergeRect(base ChannelWorkbenchRect, patch *ChannelWorkbenchPatchRect) ChannelWorkbenchRect {
	if patch == nil {
		return base
	}
	if patch.X != nil {
		base.X = *patch.X
	}
	if patch.Y != nil {
		base.Y = *patch.Y
	}
	if patch.W != nil {
		base.W = *patch.W
	}
	if patch.H != nil {
		base.H = *patch.H
	}
	return base
}

func channelWorkbenchCheckRect(rect ChannelWorkbenchRect, layout ChannelWorkbenchLayout, occupies bool, ignoreID string) error {
	if !channelWorkbenchFitsGrid(rect, layout.Grid) {
		return workbenchInvalid("面板位置超出网格范围")
	}
	if occupies && channelWorkbenchCollides(rect, layout.Panels, ignoreID) {
		return workbenchInvalid("面板位置与其他面板重叠")
	}
	return nil
}

// ---------------------------------------------------------------------------
// 增量步骤

func applyChannelWorkbenchPatchStep(layout ChannelWorkbenchLayout, step ChannelWorkbenchPatchStep) (ChannelWorkbenchLayout, error) {
	switch strings.TrimSpace(step.Op) {
	case "grid.update":
		return applyChannelWorkbenchGridUpdate(layout, step)
	case "settings.update":
		next := cloneChannelWorkbenchLayout(layout)
		if step.MobileMode == nil && step.PanelStyle == nil && step.MinimalActionsPlacement == nil && step.Accent == nil {
			return layout, workbenchInvalid("settings.update 至少需要一个字段")
		}
		if step.MobileMode != nil {
			next.Settings.MobileMode = *step.MobileMode
		}
		if step.PanelStyle != nil {
			next.Settings.PanelStyle = *step.PanelStyle
		}
		if step.MinimalActionsPlacement != nil {
			next.Settings.MinimalActionsPlacement = *step.MinimalActionsPlacement
		}
		if step.Accent != nil {
			next.Settings.Accent = *step.Accent
		}
		return next, nil
	case "panel.add":
		return applyChannelWorkbenchPanelAdd(layout, step)
	case "panel.update":
		return applyChannelWorkbenchPanelUpdate(layout, step)
	case "panel.remove":
		index := channelWorkbenchPanelIndex(layout, step.PanelID)
		if index < 0 {
			return layout, workbenchInvalid("面板不存在：%s", step.PanelID)
		}
		next := cloneChannelWorkbenchLayout(layout)
		next.Panels = append(next.Panels[:index], next.Panels[index+1:]...)
		return next, nil
	case "panel.reorder":
		if len(step.PanelIDs) != len(layout.Panels) {
			return layout, workbenchInvalid("panelIds 必须包含全部 %d 个面板", len(layout.Panels))
		}
		next := cloneChannelWorkbenchLayout(layout)
		seen := make(map[string]bool, len(step.PanelIDs))
		for position, id := range step.PanelIDs {
			index := channelWorkbenchPanelIndex(layout, id)
			if index < 0 {
				return layout, workbenchInvalid("面板不存在：%s", id)
			}
			if seen[layout.Panels[index].ID] {
				return layout, workbenchInvalid("面板 ID 重复：%s", id)
			}
			seen[layout.Panels[index].ID] = true
			next.Panels[position] = layout.Panels[index]
		}
		return next, nil
	case "layout.auto_arrange":
		return channelWorkbenchAutoArrange(layout), nil
	case "layout.sort_mobile_by_desktop":
		return channelWorkbenchSortByDesktopOrder(layout), nil
	default:
		return layout, workbenchInvalid("不支持的布局操作：%s", step.Op)
	}
}

func applyChannelWorkbenchGridUpdate(layout ChannelWorkbenchLayout, step ChannelWorkbenchPatchStep) (ChannelWorkbenchLayout, error) {
	if step.Columns == nil && step.Rows == nil && step.Gap == nil {
		return layout, workbenchInvalid("grid.update 至少需要一个字段")
	}
	next := cloneChannelWorkbenchLayout(layout)
	if step.Columns != nil {
		if !channelWorkbenchColumns[*step.Columns] {
			return layout, workbenchInvalid("网格列数只能是 12 或 24")
		}
		next = channelWorkbenchChangeColumns(next, *step.Columns)
	}
	if step.Rows != nil {
		rows := *step.Rows
		if rows > channelWorkbenchMaxRows || rows < channelWorkbenchMinRows {
			return layout, workbenchInvalid("网格行数需在 %d-%d 之间", channelWorkbenchMinRows, channelWorkbenchMaxRows)
		}
		if minimum := channelWorkbenchMinimumRows(next); rows < minimum {
			return layout, workbenchInvalid("网格行数不能小于桌面面板占用的 %d 行", minimum)
		}
		next.Grid.Rows = rows
		for index, panel := range next.Panels {
			if !channelWorkbenchPanelOccupiesGrid(panel) {
				next.Panels[index].Rect = channelWorkbenchClampRect(panel.Rect, next.Grid)
			}
		}
	}
	if step.Gap != nil {
		next.Grid.Gap = *step.Gap
	}
	return next, nil
}

func applyChannelWorkbenchPanelAdd(layout ChannelWorkbenchLayout, step ChannelWorkbenchPatchStep) (ChannelWorkbenchLayout, error) {
	if strings.TrimSpace(step.PanelID) != "" || len(step.PanelIDs) > 0 {
		return layout, workbenchInvalid("panel.add 使用 id 指定新面板 ID")
	}
	if step.Source == nil {
		return layout, workbenchInvalid("panel.add 缺少 source")
	}
	if len(layout.Panels) >= channelWorkbenchMaxPanels {
		return layout, workbenchInvalid("面板数量不能超过 %d", channelWorkbenchMaxPanels)
	}
	next := cloneChannelWorkbenchLayout(layout)
	id := strings.TrimSpace(step.ID)
	if id == "" {
		id = channelWorkbenchNextPanelID(next)
	} else if channelWorkbenchPanelIndex(next, id) >= 0 {
		return layout, workbenchInvalid("面板 ID 重复：%s", id)
	}
	panel := ChannelWorkbenchPanel{ID: id, Source: *step.Source, Chrome: "minimal"}
	if step.Title != nil {
		panel.Title = *step.Title
	}
	if step.HiddenByDefault != nil {
		panel.HiddenByDefault = *step.HiddenByDefault
	}
	if step.Chrome != nil {
		panel.Chrome = *step.Chrome
	} else if source := strings.TrimSpace(step.Source.Type); (source == "web" && strings.TrimSpace(step.Source.Display) != "link") ||
		(source == "surface" && strings.TrimSpace(step.Source.Surface) == "iform") {
		panel.Chrome = model.WebPresentationFrameless
	}
	if step.Presentation != nil {
		panel.Presentation = step.Presentation
	}
	if step.Devices != nil {
		panel.Devices = strings.TrimSpace(*step.Devices)
	}
	if step.MobileSize != nil {
		panel.MobileSize = *step.MobileSize
	}
	w, h := channelWorkbenchDefaultPanelSize(next.Grid, strings.TrimSpace(step.Source.Type))
	if step.Rect != nil && step.Rect.W != nil {
		w = *step.Rect.W
	}
	if step.Rect != nil && step.Rect.H != nil {
		h = *step.Rect.H
	}
	if w < 1 || h < 1 {
		return layout, workbenchInvalid("面板尺寸无效")
	}
	occupies := panel.Devices != "mobile"
	switch {
	case step.Rect != nil && (step.Rect.X != nil || step.Rect.Y != nil):
		if step.Rect.X == nil || step.Rect.Y == nil {
			return layout, workbenchInvalid("指定位置时 x 与 y 需同时提供")
		}
		panel.Rect = ChannelWorkbenchRect{X: *step.Rect.X, Y: *step.Rect.Y, W: w, H: h}
		if err := channelWorkbenchCheckRect(panel.Rect, next, occupies, ""); err != nil {
			return layout, err
		}
	case !occupies:
		// 仅手机面板不占用桌面网格，只需保留一个合法 rect。
		panel.Rect = channelWorkbenchClampRect(ChannelWorkbenchRect{W: w, H: h}, next.Grid)
	default:
		rect, ok := channelWorkbenchPlacePanel(&next, w, h)
		if !ok {
			return layout, workbenchInvalid("网格空间不足，无法放入面板")
		}
		panel.Rect = rect
	}
	next.Panels = append(next.Panels, panel)
	return next, nil
}

func applyChannelWorkbenchPanelUpdate(layout ChannelWorkbenchLayout, step ChannelWorkbenchPatchStep) (ChannelWorkbenchLayout, error) {
	index := channelWorkbenchPanelIndex(layout, step.PanelID)
	if index < 0 {
		return layout, workbenchInvalid("面板不存在：%s", step.PanelID)
	}
	if strings.TrimSpace(step.ID) != "" {
		return layout, workbenchInvalid("面板 ID 不能修改")
	}
	next := cloneChannelWorkbenchLayout(layout)
	panel := next.Panels[index]
	wasOnGrid := channelWorkbenchPanelOccupiesGrid(panel)
	if step.Title != nil {
		panel.Title = *step.Title
	}
	if step.Source != nil {
		panel.Source = *step.Source
	}
	if step.HiddenByDefault != nil {
		panel.HiddenByDefault = *step.HiddenByDefault
	}
	if step.Chrome != nil {
		panel.Chrome = *step.Chrome
	}
	if step.Presentation != nil {
		panel.Presentation = step.Presentation
	}
	if step.Devices != nil {
		devices, ok := channelWorkbenchPanelDevices[strings.TrimSpace(*step.Devices)]
		if !ok {
			return layout, workbenchInvalid("面板展示设备无效")
		}
		panel.Devices = devices
	}
	if step.MobileSize != nil {
		panel.MobileSize = *step.MobileSize
	}
	occupies := channelWorkbenchPanelOccupiesGrid(panel)
	if step.Rect != nil {
		panel.Rect = channelWorkbenchMergeRect(panel.Rect, step.Rect)
		if err := channelWorkbenchCheckRect(panel.Rect, next, occupies, panel.ID); err != nil {
			return layout, err
		}
	} else if occupies && !wasOnGrid && channelWorkbenchCollides(panel.Rect, next.Panels, panel.ID) {
		// 重新加入桌面网格：沿用原 rect 冲突时按新增面板规则找空位，保持数组顺序。
		probe := cloneChannelWorkbenchLayout(next)
		probe.Panels = append(probe.Panels[:index:index], probe.Panels[index+1:]...)
		rect, ok := channelWorkbenchPlacePanel(&probe, panel.Rect.W, panel.Rect.H)
		if !ok {
			return layout, workbenchInvalid("网格空间不足，面板「%s」无法加入桌面布局", panel.ID)
		}
		next.Grid = probe.Grid
		panel.Rect = rect
	}
	next.Panels[index] = panel
	return next, nil
}

// ApplyChannelWorkbenchPatchSteps runs steps in memory; each step result is validated
// so failures carry the step index. The input layout is never modified.
func ApplyChannelWorkbenchPatchSteps(layout ChannelWorkbenchLayout, steps []ChannelWorkbenchPatchStep) (ChannelWorkbenchLayout, error) {
	if len(steps) == 0 {
		return layout, workbenchInvalid("至少需要一个布局操作")
	}
	if len(steps) > channelWorkbenchMaxPatchSteps {
		return layout, workbenchInvalid("单次最多 %d 个布局操作", channelWorkbenchMaxPatchSteps)
	}
	current, err := normalizeChannelWorkbenchLayout(layout)
	if err != nil {
		return layout, err
	}
	for index, step := range steps {
		next, err := applyChannelWorkbenchPatchStep(current, step)
		if err == nil {
			next, err = normalizeChannelWorkbenchLayout(next)
		}
		if err != nil {
			return layout, &ChannelWorkbenchPatchStepError{StepIndex: index, Op: strings.TrimSpace(step.Op), Err: err}
		}
		current = next
	}
	return normalizeChannelWorkbenchLayout(current)
}

// ---------------------------------------------------------------------------
// 原子提交

// channelWorkbenchLoadForEdit returns the stored layout and its revision; a channel
// without a record starts from the default layout at revision 0.
func channelWorkbenchLoadForEdit(channelID, userID string, baseRevision uint64, designID string) (*model.ChannelModel, ChannelWorkbenchLayout, error) {
	channel, _, err := resolveChannelWorkbenchAccess(channelID, userID, true)
	if err != nil {
		return nil, ChannelWorkbenchLayout{}, err
	}
	record, err := model.ChannelWorkbenchGet(nil, channel.ID, designID)
	if err != nil {
		return nil, ChannelWorkbenchLayout{}, err
	}
	current := DefaultChannelWorkbenchLayout()
	if record == nil && designID != "" && designID != channel.ID {
		return nil, ChannelWorkbenchLayout{}, ErrChannelWorkbenchNotFound
	}
	var revision uint64
	if record != nil {
		current = decodeStoredChannelWorkbenchLayout(record.LayoutJSON)
		revision = record.LayoutRevision
	}
	// 先核对修订，避免基于过期布局报出误导性的校验错误。
	if revision != baseRevision {
		return nil, ChannelWorkbenchLayout{}, ErrChannelWorkbenchConflict
	}
	return channel, current, nil
}

func channelWorkbenchCommitLayout(channel *model.ChannelModel, userID string, baseRevision uint64, layout ChannelWorkbenchLayout, dryRun bool, designID string) (ChannelWorkbenchLayout, uint64, error) {
	normalized, err := normalizeChannelWorkbenchLayout(layout)
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	if len(encoded) > channelWorkbenchMaxLayoutBytes {
		return ChannelWorkbenchLayout{}, 0, workbenchInvalid("布局数据过大")
	}
	if dryRun {
		return normalized, baseRevision, nil
	}
	applied, err := model.ChannelWorkbenchLayoutCompareAndSet(nil, channel.ID, channel.WorldID, ChannelWorkbenchLayoutVersion, string(encoded), baseRevision, userID, designID)
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	if !applied {
		return ChannelWorkbenchLayout{}, 0, ErrChannelWorkbenchConflict
	}
	return normalized, baseRevision + 1, nil
}

// ChannelWorkbenchPatchLayout applies incremental steps atomically with one CAS write.
// dryRun returns the computed layout and baseRevision without writing.
func ChannelWorkbenchPatchLayout(channelID, userID string, baseRevision uint64, steps []ChannelWorkbenchPatchStep, dryRun bool, designIDs ...string) (ChannelWorkbenchLayout, uint64, error) {
	channel, current, err := channelWorkbenchLoadForEdit(channelID, userID, baseRevision, designTarget(designIDs))
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	next, err := ApplyChannelWorkbenchPatchSteps(current, steps)
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	return channelWorkbenchCommitLayout(channel, userID, baseRevision, next, dryRun, designTarget(designIDs))
}

// ChannelWorkbenchCheckLayout is the dry-run of ChannelWorkbenchSaveLayout: it checks
// manage permission, the revision and the strict layout rules without writing.
func ChannelWorkbenchCheckLayout(channelID, userID string, raw json.RawMessage, baseRevision uint64, designIDs ...string) (ChannelWorkbenchLayout, error) {
	channel, _, err := channelWorkbenchLoadForEdit(channelID, userID, baseRevision, designTarget(designIDs))
	if err != nil {
		return ChannelWorkbenchLayout{}, err
	}
	layout, err := ParseChannelWorkbenchLayout(raw)
	if err != nil {
		return ChannelWorkbenchLayout{}, err
	}
	layout, _, err = channelWorkbenchCommitLayout(channel, userID, baseRevision, layout, true, designTarget(designIDs))
	return layout, err
}

// ---------------------------------------------------------------------------
// 导入导出（对应 transfer.ts）

// StripChannelWorkbenchBindings 去掉世界内资源绑定；线索画板只有 main 资源，外部网页不是世界资源，均保留。
func StripChannelWorkbenchBindings(layout ChannelWorkbenchLayout) ChannelWorkbenchLayout {
	next := cloneChannelWorkbenchLayout(layout)
	for index := range next.Panels {
		source := &next.Panels[index].Source
		source.ChannelID = ""
		source.Label = ""
		if source.Type == "surface" && source.Surface != "clue-board" {
			source.ResourceID = ""
		}
	}
	return next
}

func normalizeChannelWorkbenchExportType(exportType string) (string, error) {
	switch strings.TrimSpace(exportType) {
	case "", "template":
		return "template", nil
	case "design":
		return "design", nil
	default:
		return "", workbenchInvalid("导出类型只能是 template 或 design")
	}
}

// BuildChannelWorkbenchExport builds a sealchat.workbench v1 document from an
// already permission-filtered view, so non-managers never export hidden panels.
func BuildChannelWorkbenchExport(view *ChannelWorkbenchView, exportType, name, channelName string) (ChannelWorkbenchTransferDocument, error) {
	if view == nil {
		return ChannelWorkbenchTransferDocument{}, ErrChannelWorkbenchNotFound
	}
	exportType, err := normalizeChannelWorkbenchExportType(exportType)
	if err != nil {
		return ChannelWorkbenchTransferDocument{}, err
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > channelWorkbenchMaxDocNameRunes {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("文档名称过长")
	}
	doc := ChannelWorkbenchTransferDocument{
		Kind:       ChannelWorkbenchTransferKind,
		Version:    ChannelWorkbenchTransferVersion,
		ExportType: exportType,
		ExportedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Name:       name,
		Layout:     cloneChannelWorkbenchLayout(view.Layout),
	}
	if exportType == "template" {
		doc.Layout = StripChannelWorkbenchBindings(doc.Layout)
	} else if view.WorldID != "" || view.ChannelID != "" {
		doc.Source = &ChannelWorkbenchTransferSource{WorldID: view.WorldID, ChannelID: view.ChannelID, ChannelName: channelName}
	}
	return doc, nil
}

// ParseChannelWorkbenchTransferDocument strictly decodes an export document.
func ParseChannelWorkbenchTransferDocument(raw json.RawMessage) (ChannelWorkbenchTransferDocument, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("缺少布局文档")
	}
	if len(trimmed) > channelWorkbenchMaxLayoutBytes+16*1024 {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("布局文档过大")
	}
	var envelope struct {
		Kind       string                          `json:"kind"`
		Version    int                             `json:"version"`
		ExportType string                          `json:"exportType"`
		ExportedAt string                          `json:"exportedAt"`
		Name       string                          `json:"name"`
		Source     *ChannelWorkbenchTransferSource `json:"source"`
		Layout     json.RawMessage                 `json:"layout"`
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("布局文档结构无效")
	}
	if envelope.Kind != ChannelWorkbenchTransferKind {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("不是 SealChat 布局频道导出文档")
	}
	if envelope.Version > ChannelWorkbenchTransferVersion {
		return ChannelWorkbenchTransferDocument{}, ErrChannelWorkbenchUnsupportedVersion
	}
	if envelope.Version != ChannelWorkbenchTransferVersion {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("导出文档版本无效")
	}
	exportType, err := normalizeChannelWorkbenchExportType(envelope.ExportType)
	if err != nil {
		return ChannelWorkbenchTransferDocument{}, err
	}
	layout, err := ParseChannelWorkbenchLayout(envelope.Layout)
	if err != nil {
		return ChannelWorkbenchTransferDocument{}, err
	}
	name := strings.TrimSpace(envelope.Name)
	if utf8.RuneCountInString(name) > channelWorkbenchMaxDocNameRunes {
		return ChannelWorkbenchTransferDocument{}, workbenchInvalid("文档名称过长")
	}
	return ChannelWorkbenchTransferDocument{
		Kind: envelope.Kind, Version: envelope.Version, ExportType: exportType, ExportedAt: envelope.ExportedAt,
		Name: name, Source: envelope.Source, Layout: layout,
	}, nil
}

// applyChannelWorkbenchBindings overrides resource bindings by panel ID. Unknown
// panels or fields that the source type would silently drop are rejected.
func applyChannelWorkbenchBindings(layout ChannelWorkbenchLayout, bindings map[string]ChannelWorkbenchPanelBinding) (ChannelWorkbenchLayout, error) {
	if len(bindings) == 0 {
		return layout, nil
	}
	if len(bindings) > channelWorkbenchMaxPanels {
		return layout, workbenchInvalid("绑定数量过多")
	}
	next := cloneChannelWorkbenchLayout(layout)
	ids := make([]string, 0, len(bindings))
	for id := range bindings {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		binding := bindings[id]
		index := channelWorkbenchPanelIndex(next, id)
		if index < 0 {
			return layout, workbenchInvalid("绑定的面板不存在：%s", id)
		}
		panel := &next.Panels[index]
		sourceType := panel.Source.Type
		if binding.ResourceID != nil {
			if sourceType != "surface" {
				return layout, workbenchInvalid("面板「%s」不是内部面板，不能绑定 resourceId", id)
			}
			panel.Source.ResourceID = *binding.ResourceID
		}
		if binding.ChannelID != nil || binding.Label != nil {
			if sourceType == "web" {
				return layout, workbenchInvalid("面板「%s」是外部网页，不能绑定 channelId 或 label", id)
			}
			if binding.ChannelID != nil {
				panel.Source.ChannelID = *binding.ChannelID
			}
			if binding.Label != nil {
				panel.Source.Label = *binding.Label
			}
		}
		if binding.URL != nil {
			if sourceType != "web" {
				return layout, workbenchInvalid("面板「%s」不是外部网页，不能绑定 url", id)
			}
			panel.Source.URL = *binding.URL
		}
		if binding.Title != nil {
			panel.Title = *binding.Title
		}
	}
	return normalizeChannelWorkbenchLayout(next)
}

// ResolveChannelWorkbenchDocument returns the layout an import would save:
// templates are stripped first (like the frontend), then bindings are applied.
func ResolveChannelWorkbenchDocument(doc ChannelWorkbenchTransferDocument, bindings map[string]ChannelWorkbenchPanelBinding) (ChannelWorkbenchLayout, error) {
	if doc.Kind != ChannelWorkbenchTransferKind {
		return ChannelWorkbenchLayout{}, workbenchInvalid("不是 SealChat 布局频道导出文档")
	}
	if doc.Version > ChannelWorkbenchTransferVersion {
		return ChannelWorkbenchLayout{}, ErrChannelWorkbenchUnsupportedVersion
	}
	if doc.Version != ChannelWorkbenchTransferVersion {
		return ChannelWorkbenchLayout{}, workbenchInvalid("导出文档版本无效")
	}
	exportType, err := normalizeChannelWorkbenchExportType(doc.ExportType)
	if err != nil {
		return ChannelWorkbenchLayout{}, err
	}
	layout, err := normalizeChannelWorkbenchLayout(doc.Layout)
	if err != nil {
		return ChannelWorkbenchLayout{}, err
	}
	if exportType == "template" {
		layout = StripChannelWorkbenchBindings(layout)
	}
	return applyChannelWorkbenchBindings(layout, bindings)
}

// ChannelWorkbenchApplyDocument imports a document (with optional bindings) as the
// channel layout under CAS; dryRun returns the preview without writing.
func ChannelWorkbenchApplyDocument(channelID, userID string, baseRevision uint64, doc ChannelWorkbenchTransferDocument, bindings map[string]ChannelWorkbenchPanelBinding, dryRun bool, designIDs ...string) (ChannelWorkbenchLayout, uint64, error) {
	channel, _, err := channelWorkbenchLoadForEdit(channelID, userID, baseRevision, designTarget(designIDs))
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	layout, err := ResolveChannelWorkbenchDocument(doc, bindings)
	if err != nil {
		return ChannelWorkbenchLayout{}, 0, err
	}
	return channelWorkbenchCommitLayout(channel, userID, baseRevision, layout, dryRun, designTarget(designIDs))
}

// ---------------------------------------------------------------------------
// 预设与目录（与前端 WORKBENCH_PRESETS 一致）

func channelWorkbenchPresetPanel(id, title string, rect ChannelWorkbenchRect, source ChannelWorkbenchSource) ChannelWorkbenchPanel {
	return ChannelWorkbenchPanel{ID: id, Title: title, Rect: rect, Source: source, Chrome: "minimal"}
}

func channelWorkbenchPresetDocument(name string, rows int, panels []ChannelWorkbenchPanel, settings ChannelWorkbenchSettings) ChannelWorkbenchTransferDocument {
	return ChannelWorkbenchTransferDocument{
		Kind:       ChannelWorkbenchTransferKind,
		Version:    ChannelWorkbenchTransferVersion,
		ExportType: "template",
		ExportedAt: "2026-11-15T00:00:00.000Z",
		Name:       name,
		Layout: ChannelWorkbenchLayout{
			Version:  ChannelWorkbenchLayoutVersion,
			Grid:     ChannelWorkbenchGrid{Columns: 24, Rows: rows, Gap: 8},
			Settings: settings,
			Panels:   panels,
		},
	}
}

// ChannelWorkbenchPresets returns fresh copies of the built-in templates.
func ChannelWorkbenchPresets() []ChannelWorkbenchPreset {
	character := ChannelWorkbenchSource{Type: "surface", Surface: "character"}
	tabs := ChannelWorkbenchSettings{MobileMode: "tabs"}
	return []ChannelWorkbenchPreset{
		{
			ID:          "character-wall",
			Name:        "角色卡墙",
			Description: "四张人物卡并排 + 底部频道聊天，适合 DM 屏幕或队伍总览。",
			// 数组顺序即手机标签顺序：手机上先看聊天，再逐张翻角色卡。
			Document: channelWorkbenchPresetDocument("角色卡墙", 12, []ChannelWorkbenchPanel{
				channelWorkbenchPresetPanel("chat", "频道聊天", ChannelWorkbenchRect{X: 0, Y: 8, W: 24, H: 4}, ChannelWorkbenchSource{Type: "chat"}),
				channelWorkbenchPresetPanel("pc-1", "角色 1", ChannelWorkbenchRect{X: 0, Y: 0, W: 6, H: 8}, character),
				channelWorkbenchPresetPanel("pc-2", "角色 2", ChannelWorkbenchRect{X: 6, Y: 0, W: 6, H: 8}, character),
				channelWorkbenchPresetPanel("pc-3", "角色 3", ChannelWorkbenchRect{X: 12, Y: 0, W: 6, H: 8}, character),
				channelWorkbenchPresetPanel("pc-4", "角色 4", ChannelWorkbenchRect{X: 18, Y: 0, W: 6, H: 8}, character),
			}, tabs),
		},
		{
			ID:          "map-chat",
			Name:        "地图 + 聊天",
			Description: "大幅线索画板或小剧场作为地图，右侧聊天与便签。",
			Document: channelWorkbenchPresetDocument("地图 + 聊天", 12, []ChannelWorkbenchPanel{
				channelWorkbenchPresetPanel("map", "地图", ChannelWorkbenchRect{X: 0, Y: 0, W: 17, H: 12}, ChannelWorkbenchSource{Type: "surface", Surface: "clue-board", ResourceID: "main"}),
				channelWorkbenchPresetPanel("chat", "频道聊天", ChannelWorkbenchRect{X: 17, Y: 0, W: 7, H: 8}, ChannelWorkbenchSource{Type: "chat"}),
				channelWorkbenchPresetPanel("note", "便签", ChannelWorkbenchRect{X: 17, Y: 8, W: 7, H: 4}, ChannelWorkbenchSource{Type: "surface", Surface: "note"}),
			}, tabs),
		},
		{
			ID:          "blank",
			Name:        "空白工作台",
			Description: "从空白网格开始自由添加面板。",
			Document:    channelWorkbenchPresetDocument("空白工作台", 12, []ChannelWorkbenchPanel{}, ChannelWorkbenchSettings{}),
		},
	}
}

func ChannelWorkbenchPresetDocument(id string) (ChannelWorkbenchTransferDocument, bool) {
	for _, preset := range ChannelWorkbenchPresets() {
		if preset.ID == strings.TrimSpace(id) {
			return preset.Document, true
		}
	}
	return ChannelWorkbenchTransferDocument{}, false
}

func channelWorkbenchEnumValues(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func channelWorkbenchAliasKeys(values map[string]string) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// ChannelWorkbenchCatalog is a static protocol description; it reads no business data.
func ChannelWorkbenchCatalog() map[string]any {
	return map[string]any{
		"limits": map[string]any{
			"version":        ChannelWorkbenchLayoutVersion,
			"transferKind":   ChannelWorkbenchTransferKind,
			"columns":        []int{12, 24},
			"rows":           []int{channelWorkbenchMinRows, channelWorkbenchMaxRows},
			"gap":            []int{0, channelWorkbenchMaxGap},
			"maxPanels":      channelWorkbenchMaxPanels,
			"maxLayoutBytes": channelWorkbenchMaxLayoutBytes,
			"maxPatchSteps":  channelWorkbenchMaxPatchSteps,
			"maxTitleRunes":  channelWorkbenchMaxTitleRunes,
			"maxLabelRunes":  channelWorkbenchMaxLabelRunes,
			"maxResourceId":  channelWorkbenchMaxResourceID,
			"maxUrlLength":   channelWorkbenchMaxURLLength,
			"panelIdPattern": channelWorkbenchPanelIDPattern.String(),
		},
		"enums": map[string]any{
			"displayModes":             []string{"", "chat", model.ChannelDisplayModeWorkbench},
			"sourceTypes":              []string{"surface", "chat", "theater", "web"},
			"surfaceTypes":             channelWorkbenchEnumValues(channelWorkbenchSurfaceTypes),
			"mobileModes":              channelWorkbenchEnumValues(channelWorkbenchMobileModes),
			"panelStyles":              channelWorkbenchEnumValues(channelWorkbenchPanelStyles),
			"minimalActionsPlacements": []string{"", "inside", "outside"},
			"chromes":                  channelWorkbenchEnumValues(channelWorkbenchChromes),
			"devices":                  channelWorkbenchAliasKeys(channelWorkbenchPanelDevices),
			"mobileSizes":              channelWorkbenchAliasKeys(channelWorkbenchMobileSizes),
			"webDisplays":              channelWorkbenchEnumValues(channelWorkbenchWebDisplayModes),
			"presentationActions":      []string{"visibility", "spotlight", "clear-spotlight", "reset"},
			"presentationVisibility":   []string{"shown", "hidden", "default"},
			"patchOps":                 []string{"grid.update", "settings.update", "panel.add", "panel.update", "panel.remove", "panel.reorder", "layout.auto_arrange", "layout.sort_mobile_by_desktop"},
			"exportTypes":              []string{"template", "design"},
		},
		"resourceIdHints": map[string]string{
			"iform":      "频道控件或应用实例 ID：channel_app_read(instance_list) 的 id / instanceId，或 embed_read 的 resourceId",
			"note":       "便签 ID：note_read 返回的 id（channelId 为便签所在频道，省略表示布局频道自身）",
			"clue":       "世界线索 ID：clue_read 返回的 id",
			"clue-board": "固定为 main 或留空",
			"character":  "人物卡：snapshot:<channelId>:<identityId>（identity_read 的频道角色 ID）",
			"chat":       "type=chat 不需要 resourceId；channelId 省略表示布局频道自身",
			"theater":    "type=theater 不需要 resourceId；channelId 省略表示布局频道自身",
			"web":        "type=web 使用 url（http/https 绝对地址）与 display（embed | link）",
		},
		"presets": ChannelWorkbenchPresets(),
	}
}
