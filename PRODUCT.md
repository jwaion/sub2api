# Sub2API

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

用户使用平台签发的 API 密钥调用模型，关注账户余额、用量和实际消费。管理员维护访问分组、账号和渠道，配置渠道的模型计价规则。

## Product Purpose

Sub2API 是由 tosky.io 维护的 AI API 网关分支。网关负责请求鉴权、转发、负载均衡和计费，用户与管理员在各自有权限的 Web 界面完成操作。

## Capabilities and Constraints

- 用户仪表盘展示账户余额、密钥数量、请求数、实际和标准费用、Token 趋势、模型分布和最近使用记录。
- 管理端的渠道定价支持搜索、按状态筛选、创建及编辑渠道、关联分组和管理模型定价规则。定价可以复制、导入、导出，也支持选中多个渠道操作。
- 管理端与用户端的导航和可见操作受角色、部署模式和功能开关约束。站点名称和标志可由部署方配置，默认名称为 Sub2API。

## Evidence on Hand

产品能力见 README.md。用户仪表盘位于 frontend/src/views/user/DashboardView.vue，管理端渠道定价位于 frontend/src/views/admin/ChannelsView.vue。此次选型按用户确认，同时展示用户控制台和管理后台各一页。设计图使用虚构的演示数据。
