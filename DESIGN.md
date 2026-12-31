---
name: OcservPilot
description: 自托管 ocserv 节点的中文运维控制台
colors:
  base: "#f1f5fa"
  paper: "#fff"
  rail: "#f8fafd"
  surface: "#fff"
  border: "#d6e0ec"
  control: "#a4b5cb"
  selected: "#e0edff"
  hover: "#eef4fc"
  ink: "#152a43"
  muted: "#526780"
  link: "#1b5db3"
  primary-hover: "#134b95"
  on-primary: "#fff"
  focus: "#2367bd"
  chart-up: "#7049ce"
  chart-down: "#2065be"
  fresh: "#086b42"
  fresh-bg: "#e4f6ed"
  partial: "#715500"
  partial-bg: "#fff7d8"
  partial-line: "#e8d69b"
  waiting: "#37527a"
  waiting-bg: "#edf3fc"
  danger: "#a61c12"
  danger-bg: "#ffeceb"
  danger-line: "#facac6"
  on-confirm: "#fff"
  confirm: "#b32424"
  confirm-hover: "#931919"
darkColors:
  base: "#0b1422"
  paper: "#121f31"
  rail: "#0f1a2b"
  surface: "#192a40"
  border: "#293b51"
  control: "#526984"
  selected: "#1c385a"
  hover: "#1b3049"
  ink: "#e2ecfa"
  muted: "#a1b4ce"
  link: "#88bcff"
  primary-hover: "#a8cfff"
  on-primary: "#0b1422"
  focus: "#88bcff"
  chart-up: "#bd98ff"
  chart-down: "#65b3ff"
  fresh: "#80dbaf"
  fresh-bg: "#17372e"
  partial: "#ffda86"
  partial-bg: "#392e19"
  partial-line: "#695328"
  waiting: "#a3caff"
  waiting-bg: "#203958"
  danger: "#ffa49d"
  danger-bg: "#482629"
  danger-line: "#803e44"
typography:
  body:
    fontFamily: 'system-ui, "Noto Sans CJK SC", sans-serif'
    fontSize: "14px"
    fontWeight: 400
    lineHeight: "20px"
  headline:
    fontSize: "24px"
    fontWeight: 600
    lineHeight: "32px"
  title:
    fontSize: "16px"
    fontWeight: 600
    lineHeight: "20px"
  metric:
    fontSize: "24px"
    fontWeight: 600
    lineHeight: "32px"
    letterSpacing: "-.025em"
  label:
    fontSize: "13px"
    fontWeight: 500
    lineHeight: "20px"
  mono:
    fontFamily: 'ui-monospace, "Liberation Mono", monospace'
    fontSize: "13px"
    lineHeight: "20px"
rounded:
  radius: "6px"
  popover: "8px"
  panel: "10px"
spacing:
  gap: "16px"
  mobile-gap: "12px"
  mobile-gutter: "14px"
components:
  button-primary:
    backgroundColor: "{colors.link}"
    textColor: "{colors.on-primary}"
    rounded: "{rounded.radius}"
    height: "32px"
    padding: "0 16px"
  button-secondary:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.radius}"
    height: "32px"
    padding: "0 12px"
  button-plain:
    textColor: "{colors.link}"
    padding: "0"
  button-confirm:
    backgroundColor: "{colors.confirm}"
    textColor: "{colors.on-confirm}"
    rounded: "{rounded.radius}"
    height: "32px"
    padding: "0 16px"
  input:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    height: "32px"
    rounded: "{rounded.radius}"
    padding: "0 10px"
  nav-current:
    backgroundColor: "{colors.selected}"
    textColor: "{colors.link}"
    rounded: "{rounded.radius}"
    padding: "10px 12px 10px 20px"
  tag-fresh:
    backgroundColor: "{colors.fresh-bg}"
    textColor: "{colors.fresh}"
    rounded: "{rounded.radius}"
    padding: "1px 8px"
  metrics:
    backgroundColor: "{colors.paper}"
    rounded: "{rounded.panel}"
    padding: "18px 0"
  legend:
    textColor: "{colors.muted}"
---

# Design System: OcservPilot

## Overview

界面定位为运维工作台。管理员先看在线节点与活跃连接指标，再沿状态标签定位异常记录。吸顶表头与 1px 细线划分行列，数值右对齐并保持等宽。

浅色用蓝灰背景与白色面板，深色用深海蓝背景与分层面板。主操作用钴蓝，上传用堇紫虚线，下载用天蓝实线。执行断开、轮换或世代确认前，确认框把节点和影响范围放在操作按钮之前。

- 汇总指标共享同一面板，单位紧随数值。
- 状态圆点配中文标签，趋势线同时用颜色、线型和方向文字区分。
- 长表固定表头，窄屏折叠次要列并保留操作热区。

## Colors

[共用样式表](server/static/common.css)定义语义化 CSS 变量，深色模式通过 `:root[data-theme=dark]` 覆盖为 `darkColors`。

### Primary

正文与核心读数用 `ink`。主按钮用 `link` 与 `on-primary`，悬停为 `primary-hover`。键盘焦点环用 `focus`。

### Secondary

上传用 `chart-up`（堇紫）配虚线，下载用 `chart-down`（天蓝）配实线，均从 VPN 用户视角命名。图例线长 18px、粗 2px，与文字间隔 6px。

### Neutral

页面底色用 `base`，面板用 `paper`，弹窗与悬浮菜单用 `surface`。`rail` 同时用于侧栏、表头、展开行和过期记录。分隔线用 `border`，输入控件描边用 `control`，当前导航与激活的时间预设用 `selected`，单位与说明文字用 `muted`。

### 状态色

| 语义 | 文字与底色 | 示例标签 |
| --- | --- | --- |
| 正常 | `fresh` / `fresh-bg` | 在线、成功 |
| 部分可用 | `partial` / `partial-bg` | 部分数据、计数重置、状态未知 |
| 等待 | `waiting` / `waiting-bg` | 等待心跳、排队中、已下发 |
| 异常 | `danger` / `danger-bg` | 离线、采集异常、差值异常、失败 |
| 中性 | `muted` / `base` | 待接入、已吊销、已过期 |

## Typography

正文采用系统无衬线字体并回退到 `Noto Sans CJK SC`，全局开启 `tabular-nums` 以防定时刷新时数字跳动。地址、命令、版本标识与审计字节数使用 `ui-monospace` 并回退到 `Liberation Mono`。

| 用途 | 字号 / 行高 | 字重 | 说明 |
| --- | --- | --- | --- |
| 页标题 | 24 / 32px | 600 | 登录页品牌名 30px，管理员登录标题 16px |
| 区块标题 | 16 / 20px | 600 | 对话框标题 18px |
| 指标读数 | 24 / 32px | 600 | 字距 `−0.025em`；单位 14px，恢复正常字距 |
| 正文 | 14 / 20px | 400 | 按钮字重 500 |
| 表头与表单标签 | 13 / 20px | 500 | 辅助说明字重 400 |
| 状态标签 | 12 / 20px | 400 | 单行显示；侧栏构建版本号 `12 / 18px` 等宽 |
| 等宽文本 | 13 / 20px | 400 | 连接日志详情的字节列行高 24px |

## Layout

桌面左栏展开宽 216px、收起宽 64px，顶栏高 60px。主工作区上下留 24px，左右留 `clamp(24px, 2.5vw, 52px)`，区块间距 16px。流量分析页的明细表与用户排行按 `46 : 54` 并排。

| 视口条件 | 布局变化 |
| --- | --- |
| 宽 ≥1051px 且高 ≥680px | 「活跃连接」和「连接日志」主区高度限制为视口减顶栏，长表在容器内部滚动 |
| 宽 ≤1340px | 展开侧栏缩至 194px，页边距 24px，指标数值 21px，单元格内边距收紧 |
| 宽 ≤1230px | 并列双表与今日、本月流量卡片改为单列 |
| 宽 ≤1050px | 桌面侧栏默认收起，连接日志详情改为单列，指标栏允许换行 |
| 宽 ≤760px | 改为高 56px 的吸顶栏与左侧抽屉导航，页边距 14px，区块间距 12px，总览指标按 3+2 排列 |

「节点」页在视口宽度 ≥1100px 时左侧展示列表、右侧展示吸顶详情栏（宽 `clamp(316px, 30%, 380px)`）；921–1099px 在选中行下方展开详情；≤920px 转为单列卡片，右上角菜单按钮扩至 44×44px，重命名从底部弹出。

## Elevation & Depth

区域主要靠底色与 1px 描边分隔。吸顶表头上下各带 1px `inset` 阴影，滚动时分隔线贴合表头。

| 层级 | `box-shadow` |
| --- | --- |
| 常规面板 | `0 1px 2px #00000008` |
| 操作菜单 | `0 4px 16px #0002` |
| 对话框 | `0 12px 40px #0002`，遮罩 `#0006` |

## Shapes

输入框、按钮、标签与导航项用 6px 圆角，弹出菜单用 8px，面板和对话框用 10px。时间预设按钮组仅保留两端外侧圆角，相邻边框重叠 1px。常规图标为 16×16px、描边宽 1.7、圆角端点与转角。

## Components

### 导航与构建版本

[布局模板](server/templates/admin.html)按「监控」「管理」分组，分组名后接 1px 横线。桌面导航项高 40px、字号 15px，当前项带 `aria-current="page"`、600 字重及左侧 3px 内阴影色条。侧栏底部通过 `.build-version` 显示中心构建版本：发布包为 `vX.Y.Z`，源码构建为 `dev + 短提交号`（悬停显示完整 SHA）；桌面侧栏收起时隐藏，移动端抽屉内保留。

### 桌面侧栏

顶栏左侧按钮在完整侧栏与 64px 图标栏之间切换。761–1050px 默认收起，更宽视口默认展开，手动选择写入 `localStorage`（`ocpilot.sidebar`）跨页面生效。收起后行高固定为 40px，图标只水平移动，悬停或键盘聚焦在栏外显示菜单名（`Esc` 关闭）。栏宽过渡 260ms，展开时文字延后 100ms 再用 180ms 淡入，收起时用 90ms 淡出；减少动态效果时立即切换。

### 移动端抽屉

视口 ≤760px 时，顶栏显示菜单按钮、字标（≤354px 仅显示图标）、外观切换和管理员入口。左侧抽屉宽 `min(82vw, 320px)`，底部保留管理员与退出入口，打开时锁定底层滚动，320ms 滑入、文字延后 60ms 淡入。支持点遮罩、关闭按钮、`Esc` 或左滑手势关闭（240ms 滑出），不影响桌面侧栏偏好；脚本不可用时回退为横向导航。

### 外观切换

控制台顶栏与登录页共用[主题脚本](server/static/theme.js)及 `ocpilot.login.theme` 偏好，首屏绘制前确定主题并通过 `storage` 事件同步其他标签页。控制台切换主题时通过 View Transitions 执行 220ms 整帧交叉淡化并同步重绘图表；不支持该 API 或减少动态效果时立即切换。

### 按钮、密码框与筛选

主次按钮高 32px，左右内边距分别为 16px 和 12px；禁用态透明度 0.6、光标 `progress`。登录页与修改密码页的密码框右侧均带 44×44px 明文显隐切换按钮，提交或离开页面时自动恢复掩码。键盘焦点环宽 2px，常规控件外移 2px，导航项内移 2px。

筛选栏控件底边对齐、间距 12px，桌面高 36px、移动端至少 44px。移动端折叠时间范围与粒度，校验失败时自动展开。

### 登录页

登录按钮下方居中放置三段式外观选择器（浅色、深色、自动，单格 46×44px）；自动模式在系统深色或本地时间 `18:00–06:00` 使用深色。左侧 54% 区域（≤760px 转为顶部横幅）展示缓慢往返转动的地球与流光线路，右侧居中排列最宽 352px 的表单，密码框与登录按钮高 48px。

首屏只加载当前主题对应的单张地球底图，首次手动切换主题后才同时保留昼夜双图做交叉淡化。支持 `image-set` AVIF 时按设备与网络分级加载：视口 ≥1880px 或桌面端 `≥1.25dppx` 加载 `-hd.avif`，视口 ≤760px、开启省流（`prefers-reduced-data` / `saveData`）或 `2G/3G` 慢速网络加载 `-small.avif`，其余加载标准 `.avif`，不支持时回退 `.webp`。日景图基于 NASA Earth Observatory / Reto Stöckli 的 [Blue Marble 2004 年 7 月地形图](https://science.nasa.gov/earth/earth-observatory/blue-marble-next-generation/base-topography/) 与 [Blue Marble 云层纹理](https://visibleearth.nasa.gov/images/57747/blue-marble-clouds/77558l)（NASA GSFC / Reto Stöckli、Robert Simmon，[裁切参考](https://sgvr.space/assets/orbit/earth-sources.json)）合成。

### 指标与趋势图

指标栏上下内边距 18px，列间以 1px 竖线分隔；总览的今日、本月流量分别跳往按小时、按日汇总的流量分析。总览展示近 10 分钟上下行速率，图高 260px（移动端 230px，轻触读数，点图外或纵向滚动关闭提示），空心点表示部分数据，缺测处断线。流量分析图高 226px，提示列出上传、下载与合计。[前端脚本](server/static/admin.js)关闭图表动画，以 2px 折线连接相邻样本，孤立点半径 3px、悬停半径 4px。

### 表格、活跃连接与连接详情

常规表格滚动区最高 `72vh`，表头吸顶并以 `aria-sort` 指示排序。视口 >1150px 时，「活跃连接」操作列固定在右侧；≤1150px 时折叠为两行，改用下拉框排序，右侧保留各 44×44px 的「详情」与菜单按钮，未更新连接单独计数。点击「详情」打开最宽 560px、最高 `92dvh` 的弹窗，展示传输套件、MTU、压缩、客户端信息与 RX/TX 限速；打开期间暂停刷新，关闭后立即重新拉取。

### 节点诊断与确认对话框

「节点」详情的 `ocserv 运行状态` 单独标注采样时间，并列展示运行时长、认证失败次数及增量、封禁 IPv4 数；列表缺失、过期或含坏记录时封禁数显示 `—`，有效空列表显示 `0 个`。缺测或离线用琥珀色 `.notice` 提示，错误用红色 `role="alert"`；底部复制提示 3 秒后消隐。

确认对话框宽 `min(460px, 94%)`，内边距 24px（移动端 18px），先列出目标节点与影响范围，再靠右排布默认获焦的「取消」与执行按钮。重载、解封和升级用蓝色主按钮，断开连接、变更凭据和确认新数据库 ID 用红色确认按钮。

## Do's and Don'ts

### Do

- 数值列右对齐，单位与数值同列并启用 `tabular-nums` 等宽数字。
- 趋势图同时用堇紫虚线（上传）与天蓝实线（下载）区分方向。
- 过期快照保留原值与状态标签，缺少有效速率或封禁快照时显示 `—`。

### Don't

- 不要把缺失样本画成零值，或跨过缺失时段直接连线。
- 不要只靠颜色区分在线、等待与异常状态。
- 不要把确认框的默认焦点放到执行按钮上。
