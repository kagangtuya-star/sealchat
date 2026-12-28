package pm

import (
	"errors"
	"fmt"
	"log"
	"sealchat/model"
	"sealchat/pm/gen"
	"sealchat/utils"
	"strings"

	"github.com/mikespook/gorbac"
	"github.com/samber/lo"
)

const (
	// PermUnset 未设定
	PermUnset = 0
	// PermAllowed 许可
	PermAllowed = 1
	// PermDenied 禁止
	PermDenied = 2
)

var perm *gorbac.RBAC

func GetPerm() *gorbac.RBAC {
	return perm
}

// func Can(role string, permission gorbac.Permission) bool {
// 	return perm.IsGranted(role, permission, nil)
// }

// discussionDelegablePermissions 是讨论区可以向父频道委托判定的权限集合：
// 查看、发送与消息级管理。其他频道管理类权限（频道设置、角色、成员、iForm、小剧场等）
// 在讨论区上一律拒绝，讨论区自身的管理只能走专用接口，避免借讨论区获得父频道资源管理权。
var discussionDelegablePermissions = map[string]struct{}{
	PermFuncChannelRead.ID():                  {},
	PermFuncChannelReadAll.ID():               {},
	PermFuncChannelTextSend.ID():              {},
	PermFuncChannelTextSendAll.ID():           {},
	PermFuncChannelTextSendOOC.ID():           {},
	PermFuncChannelFileSend.ID():              {},
	PermFuncChannelAudioSend.ID():             {},
	PermFuncChannelMessagePin.ID():            {},
	PermFuncChannelMessageArchive.ID():        {},
	PermFuncChannelMessageDelete.ID():         {},
	PermFuncChannelMessageReadWhisperAll.ID(): {},
}

// resolveDiscussionPermissionTarget 把讨论区上的权限判定转换为父频道上的判定。
// 返回 handled=true 时调用方应直接使用 allowed 结果。
func resolveDiscussionPermissionTarget(uid string, ch *model.ChannelModel, permissions []gorbac.Permission) (parentID string, delegated []gorbac.Permission, handled bool) {
	if ch == nil || ch.DiscussionParentID == "" {
		return "", nil, false
	}
	parent, err := model.ChannelGet(ch.DiscussionParentID)
	if err != nil || parent == nil || parent.ID == "" || parent.DiscussionParentID != "" ||
		strings.EqualFold(parent.Status, model.ChannelStatusDeleted) {
		return "", nil, true
	}
	// 所有底层读写入口都必须满足世界准入，不能借公开父频道的 visitor 角色绕过。
	if parent.WorldID != "" && !CanWithSystemRole(uid, PermModAdmin) {
		var count int64
		if err := model.GetDB().Model(&model.WorldMemberModel{}).
			Where("world_id = ? AND user_id = ?", parent.WorldID, uid).Count(&count).Error; err != nil {
			return "", nil, true
		}
		if count == 0 {
			// 已绑定机器人是频道的系统参与者，不要求额外创建世界成员行。
			user := model.UserGet(uid)
			if user == nil || !user.IsBot {
				return "", nil, true
			}
			if err := model.GetDB().Model(&model.UserRoleMappingModel{}).
				Where("user_id = ? AND role_type = ? AND role_id IN ?", uid, "channel", parent.BotBindingRoleIDs()).Count(&count).Error; err != nil || count == 0 {
				return "", nil, true
			}
		}
	}
	if !model.ChannelDiscussionAudienceAllows(ch.ID, uid) {
		return "", nil, true
	}
	if !CanWithChannelRole(uid, parent.ID, PermFuncChannelRead, PermFuncChannelReadAll) {
		return "", nil, true
	}
	for _, p := range permissions {
		if _, ok := discussionDelegablePermissions[p.ID()]; ok {
			delegated = append(delegated, p)
		}
	}
	if len(delegated) == 0 {
		return "", nil, true
	}
	return ch.DiscussionParentID, delegated, true
}

func canBase(uid, channelId, roleType string, permissions ...gorbac.Permission) bool {
	if channelId != "" {
		if ch, _ := model.ChannelGet(channelId); ch != nil && ch.DiscussionParentID != "" {
			parentID, delegated, _ := resolveDiscussionPermissionTarget(uid, ch, permissions)
			if parentID == "" || parentID == channelId {
				return false
			}
			return canBase(uid, parentID, roleType, delegated...)
		}
	}
	roles, _ := model.UserRoleMappingListByUserID(uid, channelId, roleType)

	if channelId != "" {
		ch, _ := model.ChannelGet(channelId)
		if ch.PermType == "public" {
			roleId := fmt.Sprintf("ch-%s-%s", channelId, "visitor")
			roles = append(roles, roleId)
		}
	}

	return RolesGrant(roles, permissions...)
}

// RolesGrant 供事务内已读取角色映射的调用者复用相同的 RBAC 判定。
func RolesGrant(roles []string, permissions ...gorbac.Permission) bool {
	for _, permission := range permissions {
		if gorbac.AnyGranted(perm, roles, permission, nil) {
			return true
		}
	}
	return false
}

func Can(uid string, channelId string, permissions ...gorbac.Permission) bool {
	return canBase(uid, channelId, "", permissions...)
}

func CanWithSystemRole(uid string, permissions ...gorbac.Permission) bool {
	return canBase(uid, "", "system", permissions...)
}

func CanWithChannelRole(uid string, channelId string, permissions ...gorbac.Permission) bool {
	ch, _ := model.ChannelGet(channelId)
	if ch != nil && ch.DiscussionParentID != "" {
		// 讨论区不嵌套：父频道本身不会是讨论区，递归只会发生一次。
		parentID, delegated, _ := resolveDiscussionPermissionTarget(uid, ch, permissions)
		if parentID == "" || parentID == channelId {
			return false
		}
		return CanWithChannelRole(uid, parentID, delegated...)
	}
	if ch.RootId != "" {
		// 如果是子频道，若根节点频道允许，则同时允许
		var newPerm []gorbac.Permission
		for _, i := range permissions {
			switch i.ID() {
			case PermFuncChannelReadAll.ID(), PermFuncChannelTextSendAll.ID():
				newPerm = append(newPerm, i)
			}
		}
		if ok := canBase(uid, ch.RootId, "channel", newPerm...); ok {
			return true
		}
	}

	return canBase(uid, channelId, "channel", permissions...)
}

// TODO: 是不是应该移动到service里，或者把services里的channel权限移动过来？
func sysRolesInit() {
	roleAdmin := gorbac.NewStdRole("sys-admin")
	_ = roleAdmin.Assign(PermModAdmin)
	_ = roleAdmin.Assign(PermFuncAdminServeConfig)
	_ = roleAdmin.Assign(PermFuncAdminBotTokenView)
	_ = roleAdmin.Assign(PermFuncAdminBotTokenCreate)
	_ = roleAdmin.Assign(PermFuncAdminBotTokenEdit)
	_ = roleAdmin.Assign(PermFuncAdminBotTokenDelete)
	_ = roleAdmin.Assign(PermFuncAdminUserSetEnable)
	_ = roleAdmin.Assign(PermFuncAdminUserPasswordReset)
	_ = roleAdmin.Assign(PermFuncAdminUserEdit)
	_ = roleAdmin.Assign(PermFuncChannelCreatePublic)
	_ = roleAdmin.Assign(PermFuncChannelCreateNonPublic)

	roleUser := gorbac.NewStdRole("sys-user")
	_ = roleUser.Assign(PermFuncChannelCreateNonPublic)

	roleVisitor := gorbac.NewStdRole("sys-visitor")

	_ = perm.Add(roleAdmin)
	_ = perm.Add(roleUser)
	_ = perm.Add(roleVisitor)
}

func Init() {
	perm = gorbac.New()
	sysRoles, num, _ := model.SystemRoleList(0, -1)
	chRoles, _, _ := model.ChannelRoleAllList(0, -1)

	ensureChannelIFormPerms(chRoles)
	ensureChannelMessagePinPerms(chRoles)
	ensureObserverWhisperReadPerms(chRoles)
	ensureChannelTheaterPerms(chRoles)

	if num == 0 {
		// 目前system roles表还未实用，每次创建是设计的一部分而不是bug
		sysRolesInit()
	} else {
		for _, i := range sysRoles {
			lst, _ := model.RolePermissionList(i.ID)
			role := gorbac.NewStdRole(i.ID)

			for _, j := range lst {
				_ = role.Assign(gorbac.NewStdPermission(j))
			}
			_ = perm.Add(role)
		}
	}

	for _, i := range chRoles {
		lst, _ := model.RolePermissionList(i.ID)
		role := gorbac.NewStdRole(i.ID)

		for _, j := range lst {
			_ = role.Assign(gorbac.NewStdPermission(j))
		}
		_ = perm.Add(role)
	}
}

func ensureChannelIFormPerms(chRoles []*model.ChannelRoleModel) {
	targetPerms := []gorbac.Permission{
		PermFuncChannelIFormManage,
		PermFuncChannelIFormBroadcast,
	}
	for _, role := range chRoles {
		if role == nil {
			continue
		}
		if !(strings.HasSuffix(role.ID, "-owner") || strings.HasSuffix(role.ID, "-admin")) {
			continue
		}
		ensureRoleHasPermissions(role.ID, targetPerms)
	}
}

func ensureChannelMessagePinPerms(chRoles []*model.ChannelRoleModel) {
	targetPerms := []gorbac.Permission{PermFuncChannelMessagePin}
	for _, role := range chRoles {
		if role == nil {
			continue
		}
		if !(strings.HasSuffix(role.ID, "-owner") || strings.HasSuffix(role.ID, "-admin") || strings.HasSuffix(role.ID, "-member")) {
			continue
		}
		ensureRoleHasPermissions(role.ID, targetPerms)
	}
}

func ensureObserverWhisperReadPerms(chRoles []*model.ChannelRoleModel) {
	targetPerms := []gorbac.Permission{PermFuncChannelMessageReadWhisperAll}
	for _, role := range chRoles {
		if role == nil {
			continue
		}
		if !(strings.HasSuffix(role.ID, "-ob") || strings.HasSuffix(role.ID, "-spectator")) {
			continue
		}
		ensureRoleHasPermissions(role.ID, targetPerms)
	}
}

func ensureChannelTheaterPerms(chRoles []*model.ChannelRoleModel) {
	all := TheaterChannelPermissions()
	viewer := []gorbac.Permission{PermFuncChannelTheaterView}
	member := []gorbac.Permission{PermFuncChannelTheaterView, PermFuncChannelTheaterObjectEditDelegated, PermFuncChannelTheaterActionTrigger}
	for _, role := range chRoles {
		if role == nil {
			continue
		}
		switch {
		case strings.HasSuffix(role.ID, "-owner"), strings.HasSuffix(role.ID, "-admin"):
			ensureRoleHasPermissions(role.ID, all)
		case strings.HasSuffix(role.ID, "-member"):
			ensureRoleHasPermissions(role.ID, member)
		case strings.HasSuffix(role.ID, "-ob"), strings.HasSuffix(role.ID, "-spectator"):
			ensureRoleHasPermissions(role.ID, viewer)
		}
	}
}

func ensureRoleHasPermissions(roleID string, perms []gorbac.Permission) {
	if roleID == "" || len(perms) == 0 {
		return
	}
	existing, err := model.RolePermissionList(roleID)
	if err != nil {
		log.Printf("查询角色权限失败 role=%s err=%v", roleID, err)
		return
	}
	existingSet := make(map[string]struct{}, len(existing))
	for _, permID := range existing {
		existingSet[permID] = struct{}{}
	}
	var missing []string
	for _, perm := range perms {
		if _, ok := existingSet[perm.ID()]; !ok {
			missing = append(missing, perm.ID())
		}
	}
	if len(missing) == 0 {
		return
	}
	if err := model.RolePermissionBatchCreate(roleID, missing); err != nil {
		log.Printf("回填角色权限失败 role=%s err=%v", roleID, err)
	}
}

func GetAllSysPermByUid(uid string) *utils.SyncSet[string] {
	roles, _ := model.UserRoleMappingListByUserID(uid, "", "system")
	permSet := &utils.SyncSet[string]{}

	for _, name := range roles {
		r, _, err := perm.Get(name)
		if err != nil {
			continue
		}
		if x, ok := r.(*gorbac.StdRole); ok {
			lo.Map(x.Permissions(), func(item gorbac.Permission, index int) string {
				key := item.ID()
				permSet.Add(key)
				return key
			})
		}
	}

	return permSet
}

func PermissionStrListByRoleId(roleId string) []string {
	r, _, err := perm.Get(roleId)
	if err != nil {
		return nil
	}
	if x, ok := r.(*gorbac.StdRole); ok {
		return lo.Map(x.Permissions(), func(item gorbac.Permission, index int) string {
			return item.ID()
		})
	}
	return nil
}

func ChannelRoleSetWithoutDB(roleId string, perms []gorbac.Permission) {
	roleCur := gorbac.NewStdRole(roleId)
	for _, perm := range perms {
		if err := roleCur.Assign(perm); err != nil {
			log.Printf("分配权限失败: %v", err)
		}
	}

	if _, _, err := perm.Get(roleId); !errors.Is(err, gorbac.ErrRoleNotExist) {
		_ = perm.Remove(roleId)
	}

	if err := perm.Add(roleCur); err != nil {
		log.Printf("添加角色到RBAC系统失败: %v", err)
	}
}

func ChannelRolePermsGet(roleId string) []string {
	r, _, err := perm.Get(roleId)
	if err != nil {
		return nil
	}

	if x, ok := r.(*gorbac.StdRole); ok {
		return lo.Map(x.Permissions(), func(item gorbac.Permission, index int) string {
			return item.ID()
		})
	}

	return nil
}

// RolePermApply 应用权限
func RolePermApply(roleId string, permLstNext []string) {
	oldAllowed := PermissionStrListByRoleId(roleId)
	newAllowed := permLstNext

	// 因此 O - N 为需要被删除的， N - O 为需要被添加的
	toDelete, toAdd := lo.Difference(oldAllowed, newAllowed)

	// 对不规范的权限进行过滤
	filterByMap := func(m map[string]string) func(string, int) bool {
		return func(x string, _ int) bool {
			_, ok := m[x]
			return ok
		}
	}

	chId := model.ExtractChIdFromRoleId(roleId)
	if chId != "" {
		toAdd = lo.Filter(toAdd, filterByMap(gen.PermChannelMap))
	} else {
		toAdd = lo.Filter(toAdd, filterByMap(gen.PermSystemMap))
	}

	_ = model.RolePermissionBatchCreate(roleId, toAdd)
	_ = model.RolePermissionBatchDelete(roleId, toDelete)

	// 设置内存中权限
	var perms []gorbac.Permission
	for _, i := range permLstNext {
		perms = append(perms, gorbac.NewStdPermission(i))
	}
	ChannelRoleSetWithoutDB(roleId, perms)
}
