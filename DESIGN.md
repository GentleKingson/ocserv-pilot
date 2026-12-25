---
name: OcservPilot
description: 自托管 ocserv 节点的中文运维控制台
colors:
  ink: "#1d1d1d"
  paper: "#fff"
  rail: "#fafafa"
  border: "#e6e6e6"
  control: "#d4d4d4"
  selected: "#ededed"
  muted: "#646464"
  link: "#374859"
  focus: "#2367bd"
  chart-up: "#8D58EE"
  chart-down: "#4290F0"
  confirm: "#b32424"
  fresh: "#086b42"
  fresh-bg: "#e4f6ed"
  partial: "#715500"
  partial-bg: "#fff6c7"
  waiting: "#37527a"
  waiting-bg: "#edf3fc"
  danger: "#a61c12"
  danger-bg: "#ffeceb"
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
    backgroundColor: "{colors.ink}"
    textColor: "{colors.paper}"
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
    textColor: "{colors.paper}"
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
    textColor: "{colors.ink}"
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

管理员先扫一眼在线节点和活跃连接，再沿着异常状态找到具体记录。白底上用浅灰表头和细线固定阅读顺序，留出足够空间让数字按列对齐。

浅灰分区、细边框和轻阴影让面板层次清楚，控件保持紧凑。主操作用石墨黑，上传用堇紫，下载用天蓝。管理员准备断开连接时，确认框把节点、目标和影响范围放在按钮之前。

**Key Characteristics:**

- 指标并排共享一个面板，单位紧跟数值。
- 状态点配中文标签，流量线配线型和方向文字。
- 长表保留表头，窄屏保留操作入口。

## Colors

[控制台样式表](server/static/admin.css)中的 CSS 变量定义基础色。状态标签和确认按钮的颜色取自各自选择器。

### Primary

**石墨黑**（`ink`）用于正文、关键数值和主按钮底色。主按钮反白，悬停时底色变为 `#383838`。链接用灰蓝（`link`），键盘焦点用独立的焦点蓝（`focus`）。

### Secondary

**堇紫**（`chart-up`）配虚线，**天蓝**（`chart-down`）配实线。两条线都从 VPN 用户视角命名。图例线长 18px、粗 2px，与文字相隔 6px。

### Neutral

纸白（`paper`）用于页面和面板。侧栏灰（`rail`）也用于表头、展开行和过期数据。分隔线用 `border`，可输入控件用较深的 `control`。当前导航和选中的时间范围用 `selected`，单位和补充说明用 `muted`。

### 状态色

| 标签 | 文字与底色 | 示例 |
| --- | --- | --- |
| 正常 | `fresh` / `fresh-bg` | 在线 |
| 部分可用 | `partial` / `partial-bg` | 部分数据、计数重置 |
| 等待 | `waiting` / `waiting-bg` | 等待心跳 |
| 异常 | `danger` / `danger-bg` | 离线、差值异常 |
| 中性 | `#545454` / `#efefef` | 待接入、已吊销 |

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

桌面固定左栏宽 216px，顶栏高 60px。主区上下各留 24px，左右用 `clamp(24px, 2.5vw, 52px)`，区块间距 16px。摘要右列取 26%，至少 285px。并列表格按 46∶54 分配剩余宽度。

| 视口条件 | 布局变化 |
| --- | --- |
| 宽 ≥1051px 且高 ≥680px | 活跃连接和连接日志主区限高为视口减顶栏，长表在内部滚动 |
| 宽 ≤1340px | 左栏缩至 194px，页边距 24px，指标栏数值缩至 21px |
| 宽 ≤1230px | 并列表格改为单列 |
| 宽 ≤1050px | 摘要和审计详情改为单列，合计横排两列，指标可换行 |
| 宽 ≤760px | 导航移到顶部横向滚动，隐藏分组名和导航图标。顶栏高 40px，页边距 14px，区块间距 12px，合计纵排 |

节点操作列另看表格滚动容器的宽度。容器宽度 ≤760px 时，操作列固定在右侧，菜单按钮扩大至 44×44px。桌面窄表同样适用。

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

**导航**　[页面模板](server/templates/admin.html)按「监控」「管理」分组。桌面分组标题后接 1px 横线，导航项字号 15px，内边距 10px 12px 10px 20px。手机端字号 14px，内边距 8px 10px，最小高度 44px，悬停底色为 `#ededee`。当前项用 `aria-current="page"` 和 600 字重。系统深色偏好只切换品牌资源和字标衬底，工作区保持浅色。

**按钮与焦点**　主按钮和次按钮高 32px，左右各留 16px 和 12px。次按钮白底描边，悬停时用选中灰。行内文字按钮悬停显示下划线。禁用按钮透明度为 0.6，光标为 `progress`。键盘焦点环宽 2px，常规控件外移 2px，导航项内移 2px。

**筛选**　筛选项底部对齐，间隔 12px，空间不足时换行。标签距输入框 6px。输入框和选择框高 32px，左右各留 10px，悬停边框为 `#a3a3a3`。

**登录**　登录按钮下方居中放置三段式外观选择器。太阳、月亮和半明半暗的圆分别表示浅色、深色和自动切换。每段点击区域为 46×44px，滑块标出当前选择。默认自动，系统为深色或访问设备的本地时间在 18:00 至次日 06:00 之间时使用深色，其余时间使用浅色。浏览器记住手动选择，切回自动时清除偏好。

浅色模式用亚洲日景、雾蓝白背景和深蓝按钮，深色模式用亚洲夜景、深蓝背景和浅金色按钮。左侧 54% 展示地球，向右渐隐。地球缓慢往返转动，节点交错明暗，光点沿金色线路移动。系统偏好减少动态效果时只显示对应的静态图，并停用滑块过渡。右侧图标、Ocserv Pilot 品牌名与表单居中排列。表单最宽 352px，密码框与登录按钮高 48px。宽度不超过 760px 时地球改为顶部横幅，向下渐隐。

日景图以 NASA Earth Observatory / Reto Stöckli 的 [Blue Marble 2004 年 7 月地形图](https://science.nasa.gov/earth/earth-observatory/blue-marble-next-generation/base-topography/) 为底图，叠加 [Blue Marble 云层纹理](https://visibleearth.nasa.gov/images/57747/blue-marble-clouds/77558l)（NASA GSFC / Reto Stöckli、Robert Simmon，[裁切来源](https://sgvr.space/assets/orbit/earth-sources.json)）。视角、云层位置、光照和线路经过调整。

**指标与趋势**　指标栏上下各留 18px，列间用竖线。可点击的指标悬停时底色变为侧栏灰。常规图高 226px，摘要图高 212px。[图表脚本](server/static/admin.js)关闭动画，用 2px 直线连接相邻样本。上传虚线画 5px、空 3px。零值和孤立样本用半径 3px 的点，悬停半径为 4px。

**表格与详情**　普通单元格内边距 12px 16px，视口宽 ≤1340px 时改为 9px 12px。常规滚动容器最高 72vh，表头吸顶。活跃连接操作列始终靠右固定。排序表头用 `aria-sort` 切换箭头，[连接日志](server/templates/history.html)用 `aria-expanded` 同步详情箭头。空态文字居中，内边距 28px。

**标签与反馈**　状态标签内边距 1px 8px，同色圆点直径 6px。采集不全时用浅黄提示条，错误用浅红 `role="alert"`。复制反馈出现在底部上方 24px，3 秒后清除。[运维记录](server/templates/operations.html)在状态下方显示命令详情。

**确认对话框**　宽 `min(460px, 94%)`，内边距 24px。先写影响范围，再靠右排列「取消」和「确认」。取消默认获得焦点，确认用红底，悬停加深到 `#931919`。

## Do's and Don'ts

### Do:

- **Do** 让数值列右对齐，单位与数值同列，保留等宽数字。
- **Do** 同时标出上传虚线和下载实线，让灰度下也能识别方向。
- **Do** 让过期记录保留原值和状态说明，缺少有效速率时显示「—」。

### Don't:

- **Don't** 把缺失样本画成零值，或跨过缺失时段连线。
- **Don't** 只用颜色表示在线、等待或异常。
- **Don't** 把确认框的默认焦点放到执行按钮上。
