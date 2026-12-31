# 剧场联查

[文件入口](README.md) · [舞台约束](../../ui/src/views/theater/stage/AGENTS.md)

[StageApp.vue](../../ui/src/views/theater/stage/StageApp.vue) 处理交互和画面，[StageStore.ts](../../ui/src/views/theater/stage/StageStore.ts) 管理场景与对象状态。先判断异常发生在状态还是渲染。

| 任务 | 阅读路径 |
| --- | --- |
| 场景切换 | `handleSceneClick` 发出 `sceneSwitchRequested`，跟到 [TheaterView.vue](../../ui/src/views/theater/host/TheaterView.vue) 的 `requestSceneSwitch`。按权限分支看 `switchPublishedScene` 或 `applyScene` |
| 切换动画残留 | 在 StageApp 对照 `prepareSceneMorph`、`startSceneMorph`、`finishSceneMorph` |
| 拖动、分组、撤销 | 在 StageStore 查 `objectWorldPosition`、`setParent`。核对 `beginObjectEdit` 与 `commitObjectEdit`、`cancelObjectEdit` 是否配对 |
| 对象消失或层级错误 | 从 `syncObjects` 查 `createObjectNode`、`updateObjectNode` 和 `syncObjectRenderBands`。场景背景另查 `syncSurface` |
| 导入资源缺失 | 区分 `importTheaterPackageFile` 与 `importCCFOLIAPackageFile`。后者联查 [导入服务](../../service/theater_ccfolia_import.go) 的 `loadCCFOLIAResources`、`convertCCFOLIABackup` |

异步资源串场时对照 `captureTheaterRequestScope` 和 `isCurrentTheaterRequestScope`。回归入口包括 [场景同步](../../ui/scripts/theater-scene-sync-regression.cjs)、[坐标系](../../ui/scripts/theater-stage-coordinate-space-regression.cjs)、[渲染层次](../../ui/scripts/theater-stage-render-bands-regression.cjs) 和 [导入](../../service/theater_ccfolia_import_test.go)。
