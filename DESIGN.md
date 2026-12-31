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

**Creative North Star: "运维工作台"**

管理员先扫一眼在线节点和活跃连接，再沿着异常状态找到具体记录。用固定表头和细线区分行列，留出足够空间让数字按列对齐。

浅色用蓝灰背景和白色面板，深色用深海蓝背景和稍亮的面板。主操作用蓝色，上传用堇紫，下载用天蓝。管理员准备断开连接时，确认框把节点、目标和影响范围放在按钮之前。

**Key Characteristics:**

- 指标并排共享一个面板，单位紧跟数值。
- 状态点配中文标签，流量线配线型和方向文字。
- 长表保留表头，窄屏保留操作入口。

## Colors

[共用样式表](server/static/common.css)中的 CSS 变量定义基础色。浅色使用 `colors`，深色通过 `:root[data-theme=dark]` 覆盖 `darkColors` 中列出的颜色。

### Primary

正文、关键数值用 `ink`。主按钮用 `link` 和 `on-primary`，悬停底色用 `primary-hover`。键盘焦点用 `focus`。

### Secondary

**堇紫**（`chart-up`）配虚线，**天蓝**（`chart-down`）配实线。两条线都从 VPN 用户视角命名。图例线长 18px、粗 2px，与文字相隔 6px。

### Neutral

工作区使用 `base`，面板使用 `paper`，弹窗和悬浮菜单使用 `surface`。侧栏底色（`rail`）也用于表头、展开行和过期数据。分隔线用 `border`，可输入控件用较深的 `control`。当前导航和选中的时间范围用 `selected`，单位和补充说明用 `muted`。

### 状态色

| 标签 | 文字与底色 | 示例 |
| --- | --- | --- |
| 正常 | `fresh` / `fresh-bg` | 在线 |
| 部分可用 | `partial` / `partial-bg` | 部分数据、计数重置 |
| 等待 | `waiting` / `waiting-bg` | 等待心跳 |
| 异常 | `danger` / `danger-bg` | 离线、差值异常 |
| 中性 | `muted` / `base` | 待接入、已吊销 |

## Typography

正文沿用系统字体，中文回退到 Noto Sans CJK SC。全页启用 `tabular-nums`，实时更新时同位数的数字保持等宽。地址、命令和代码使用 `ui-monospace`，再回退到 Liberation Mono 和通用等宽字体。

| 用途 | 字号 / 行高 | 字重 | 用法 |
| --- | --- | --- | --- |
| 页标题 | 24 / 32px | 600 | 登录页品牌名 30px，管理员登录 16px |
| 区块标题 | 16 / 20px | 600 | 对话框标题为 18px |
| 指标 | 24 / 32px | 600 | 字距 −0.025em，单位恢复正常字距，字号 14px |
| 正文 | 14 / 20px | 400 | 普通按钮字重 500 |
| 表头、表单标签 | 13 / 20px | 500 | 辅助文字字重 400 |
| 状态标签 | 12 / 20px | 400 | 短语保持一行 |
| 等宽文本 | 13 / 20px | 400 | 审计详情的等宽列行高 24px |

## Layout

桌面左栏展开时宽 216px，收起时宽 64px，顶栏高 60px。主区上下各留 24px，左右用 `clamp(24px, 2.5vw, 52px)`，区块间距 16px。摘要右列取 26%，至少 285px。并列表格按 46∶54 分配剩余宽度。

| 视口条件 | 布局变化 |
| --- | --- |
| 宽 ≥1051px 且高 ≥680px | 活跃连接和连接日志主区限高为视口减顶栏，长表在内部滚动 |
| 宽 ≤1340px | 展开时左栏缩至 194px，页边距 24px，指标栏数值缩至 21px |
| 宽 ≤1230px | 并列表格改为单列 |
| 宽 ≤1050px | 桌面侧栏默认收起，摘要和审计详情改为单列，合计横排两列，指标可换行 |
| 宽 ≤760px | 左侧抽屉导航，吸顶栏高 56px，页边距 14px，区块间距 12px，总览指标按 3+2 排列，今日和本月流量并排 |

节点页在视口宽度 ≥1100px 时左侧显示固定列宽比例的列表，右侧显示所选节点详情。中间宽度在表格行下展开详情。宽度 ≤920px 时改为单列卡片，右上角操作按钮为 44×44px，活跃连接、最后心跳和 Agent 版本三列对齐，重命名从底部打开。

## Elevation & Depth

侧栏和内容区靠底色与 1px 边框分开。表头上下各有一条 1px 内阴影，滚动时分隔线跟着表头走。

| 层次 | box-shadow |
| --- | --- |
| 普通面板 | `0 1px 2px #00000008` |
| 操作菜单 | `0 4px 16px #0002` |
| 对话框 | `0 12px 40px #0002`，遮罩为 `#0006` |

## Shapes

输入框、按钮、标签和导航项用 6px 圆角，弹出菜单用 8px，面板和对话框用 10px。时间范围按钮组只保留两端外侧圆角，相邻边框重叠 1px。常规图标为 16×16px，描边宽 1.7，端点和转角均为圆形。

## Components

**导航**　[页面模板](server/templates/admin.html)按「监控」「管理」分组。桌面分组标题后接 1px 横线，导航项字号 15px，内边距 10px 12px 10px 20px。手机抽屉字号 15px，图标 20px，菜单行高 48px，悬停底色用 `hover`。当前项用 `aria-current="page"` 和 600 字重。字标和工作区使用同一主题。

**侧栏**　顶栏左侧按钮在完整导航和 64px 图标栏之间切换。未手动设置时，宽度 761–1050px 默认收起，更宽时默认展开。手动选择保存在浏览器中，跨页面和重新登录后生效。收起后保留品牌图标、分组分隔线和原有纵向间距。菜单行高固定为 40px，图标只水平移动，文字淡出。悬停或键盘聚焦显示菜单名，Esc 关闭提示。侧栏和工作区同步过渡 260ms。展开时字标、分组和菜单文字延后 100ms 再用 180ms 淡入，收起时用 90ms 淡出，减少动态效果时立即切换。

**手机导航**　宽度不超过 760px 时，顶栏显示菜单按钮、字标、外观选项和管理员入口。宽度不超过 354px 时字标仅显示图标。左侧抽屉宽 82vw，最大 320px，底部保留管理员和退出入口。抽屉覆盖内容，打开时锁定页面滚动，320ms 滑入，文字延后 60ms 淡入。点遮罩、关闭按钮、按 Esc 或向左滑动均可关闭，240ms 滑出。减少动态效果时立即切换。每页默认关闭，独立于桌面侧栏偏好。脚本不可用时保留横向导航。

**外观**　顶栏管理员入口左侧和登录页共用[主题脚本](server/static/theme.js)及同源浏览器偏好 `ocpilot.login.theme`。首屏绘制前确定主题，其他标签页通过 storage 事件同步。控制台切换主题时通过 View Transitions 做 220ms 整帧交叉淡化（图表同步重绘、不拆分元素过渡），不支持的浏览器或减少动态效果时立即同步切换。

**按钮与焦点**　主按钮和次按钮高 32px，左右各留 16px 和 12px。次按钮使用面板底色和描边，悬停时用选中底色。行内文字按钮悬停显示下划线。禁用按钮透明度为 0.6，光标为 `progress`。键盘焦点环宽 2px，常规控件外移 2px，导航项内移 2px。

**筛选**　筛选项底部对齐，间隔 12px，空间不足时换行。标签距输入框 6px。筛选控件高 36px，手机端至少 44px，悬停边框用 `link`。手机端可展开时间范围和粒度，校验失败时自动展开。

**登录**　登录按钮下方居中放置三段式外观选择器。太阳、月亮和半明半暗的圆分别表示浅色、深色和自动切换。每段点击区域为 46×44px，滑块标出当前选择。默认自动，系统为深色或访问设备的本地时间在 18:00 至次日 06:00 之间时使用深色，其余时间使用浅色。浏览器记住手动选择，切回自动时清除偏好。

浅色模式用亚洲日景、雾蓝白背景和深蓝按钮，深色模式用亚洲夜景、深蓝背景和浅金色按钮。左侧 54% 展示地球，向右渐隐。地球缓慢往返转动，节点交错明暗，光点沿金色线路移动。系统偏好减少动态效果时只显示对应的静态图，并停用滑块过渡。右侧图标、Ocserv Pilot 品牌名与表单居中排列。表单最宽 352px，密码框与登录按钮高 48px。宽度不超过 760px 时地球改为顶部横幅，向下渐隐。

日景图以 NASA Earth Observatory / Reto Stöckli 的 [Blue Marble 2004 年 7 月地形图](https://science.nasa.gov/earth/earth-observatory/blue-marble-next-generation/base-topography/) 为底图，叠加 [Blue Marble 云层纹理](https://visibleearth.nasa.gov/images/57747/blue-marble-clouds/77558l)（NASA GSFC / Reto Stöckli、Robert Simmon，[裁切来源](https://sgvr.space/assets/orbit/earth-sources.json)）。视角、云层位置、光照和线路经过调整。

**指标与趋势**　指标栏上下各留 18px，列间用竖线。可点击的指标悬停时底色变为侧栏灰。总览的今日、本月流量分别链接到按小时、按日汇总的流量分析。总览展示最近 10 分钟的上下行速率，图高 260px，空心点表示部分数据，缺测时断线。流量分析展示累计用量，图高 226px，提示中显示上传、下载与合计。[图表脚本](server/static/admin.js)关闭动画，用 2px 直线连接相邻样本。上传虚线画 5px、空 3px。孤立样本用半径 3px 的点，悬停半径为 4px。

**手机总览**　标题、更新时间和刷新按钮同排，时间跟随浏览器时区并标注短偏移（如 `UTC+8`，回退为 `UTC`）。状态指标下方两列显示上传和下载速率，单位单独一行。刷新时仅变化的数值用 200ms 淡入，减少动态效果时立即更新。速率图高 230px，轻触或横滑查看读数，点图外或纵向滚动时关闭提示。

**表格与详情**　普通单元格内边距 12px 16px，视口宽 ≤1340px 时改为 9px 12px。常规滚动容器最高 72vh，表头吸顶。排序表头用 `aria-sort` 切换箭头，[连接日志](server/templates/history.html)用 `aria-expanded` 同步详情箭头。空态文字居中，内边距 28px。

**活跃连接**　宽度超过 1150px 时，操作列固定在表格右侧。≤1150px 时改为两行：左侧显示用户名、节点和客户端地址，中间用 ↑、↓ 标出速率，右侧保留「详情」和操作菜单，点击区域各为 44×44px。排序改用下拉框。未更新的连接单独计数。

**连接详情**　弹窗最宽 560px，最高 92dvh。标题固定在顶部，显示用户名和节点。字段名靠左，值用等宽字体靠右，长文本换行。打开后暂停刷新，标明采样时间；关闭后重新获取列表。扩展信息缺失时说明原因，保留基础字段。

**节点诊断**　「ocserv 运行状态」单独标注更新时间，避免把 Agent 心跳当成服务采样时间。并列显示已运行时长、认证失败次数和封禁 IP 数。认证失败增量附采样间隔，重启后提示重新计数。过期或缺失的封禁数显示「—」，有效空列表显示「0 个」。

**标签与反馈**　状态标签内边距 1px 8px，同色圆点直径 6px。离线、采集异常或数据不完整时用琥珀色提示条，错误用红色 `role="alert"`。复制反馈出现在底部上方 24px，3 秒后清除。[运维记录](server/templates/operations.html)在状态下方显示命令详情。

**确认对话框**　宽 `min(460px, 94%)`，内边距 24px，手机端 18px。先写节点和影响范围，再靠右排列「取消」和执行按钮。取消默认获得焦点。重载配置、解封和升级使用普通主按钮。升级前标明新旧版本、采集暂停和启动时限。断开连接、变更凭据和确认新数据库 ID 使用红色确认按钮。

## Do's and Don'ts

### Do:

- **Do** 让数值列右对齐，单位与数值同列，保留等宽数字。
- **Do** 同时标出上传虚线和下载实线，让灰度下也能识别方向。
- **Do** 让过期记录保留原值和状态说明，缺少有效速率时显示「—」。

### Don't:

- **Don't** 把缺失样本画成零值，或跨过缺失时段连线。
- **Don't** 只用颜色表示在线、等待或异常。
- **Don't** 把确认框的默认焦点放到执行按钮上。
