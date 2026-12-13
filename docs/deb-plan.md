# OcservPilot 原生 DEB 部署计划

首版为 `0.1.0`，Git 标签为 `v0.1.0`，后续遵循 SemVer。安装方式见 [部署手册](deploy.md)。

## 1. 软件包

沿用单一 Go 入口，使用 `CGO_ENABLED=0` 为 Linux amd64 和 arm64 各构建一次。用 `dpkg-deb` 将同一架构的产物分别装入两个包，按包名分别放置许可、配置模板和文档，避免同机文件冲突。两包均保留项目及 Chart.js 许可。

| 包名 | 独占程序路径 | 服务账户 |
| --- | --- | --- |
| ocservpilot-server | `/usr/bin/ocpilot-server` | ocservpilot-server |
| ocservpilot-agent | `/usr/bin/ocpilot-agent` | ocservpilot |

Agent 声明 `Depends: sudo, ca-certificates`、`Suggests: ocserv`。由 `ocpilot doctor agent` 检查 occtl 与采集条件。管理员负责 ocserv 配置和服务启停。

管理员从 GitHub Releases 下载对应文件、核对摘要后执行 `sudo apt install ./ocservpilot-server_0.1.0_amd64.deb`，升级时指定新版文件。普通 `apt upgrade` 无法从 Releases 发现新版。

改用 `deploy/package.sh` 直接打 DEB，移除 tar.gz 发布逻辑和 `deploy/install.sh`。不做旧部署迁移、CLI 兼容层、复杂回滚、自动更新、APT 软件源、Docker、通用安装器或额外打包框架。

## 2. 命令与权限

两个包各自向 `update-alternatives` 的 `ocpilot` 组注册自己的路径，统一提供 `/usr/bin/ocpilot`。升级期间保留候选，卸载仅注销本包候选。卸载任一角色后另一角色仍可使用统一命令，最后一个卸载后移除入口。

管理员使用 `sudo -u ocservpilot-server ocpilot admin reset-password` 初始化密码，以 root 运行 `ocpilot doctor server` 和 `ocpilot doctor agent`。更新 CLI 帮助、doctor 校验与降权子进程。systemd 直接执行对应角色程序，sudoers、Agent 的两处 sudo 调用及断线 Hook 固定使用 `/usr/bin/ocpilot-agent`。保留两个精确授权入口、visudo 校验和采集日志策略。

两个角色的 unit 随包安装到 `/usr/lib/systemd/system/ocservpilot-<角色>.service`，安装及移除后执行 `systemctl daemon-reload`。doctor 校验该路径和对应角色的真实二进制，保留对属主、权限及父目录的检查。统一入口是符号链接，不用于这些检查。

## 3. APT 生命周期

保持项目名、包名、服务名、账户、配置和数据目录不变。

| 操作 | 预期行为 |
| --- | --- |
| 首装 | 创建专用账户与目录，配置权限为 root 和对应服务组 0640。服务不启动、不启用。管理员初始化或填写配置后手动启用 |
| 升级 | 先中心后节点。管理员逐角色停服、备份、安装新版、手动启动并诊断。保留原开机自启状态、配置、数据库和待传事件 |
| remove | 停用并移除对应服务、程序及其授权，保留配置、数据库、Spool 和账户。卸载 Agent 前解除 Hook 引用并使配置生效 |
| purge | 在 remove 基础上删除对应配置与默认数据目录，Agent 另清除断线 Spool。保留账户和默认数据目录外的数据库 |

## 4. 单工作流发布

直接修改 [现有工作流](../.github/workflows/acceptance.yml)。推送正式版本标签 `vX.Y.Z` 触发，默认权限为 `contents: read`。用 `needs` 串联任务，Artifact 传递文件。

1. **构建**。扩展现有 `lock` 任务，校验标签、运行核心回归、锁定 ocserv 版本。每种架构只编译一次，从标签去掉 `v` 得到 DEB 的 Version，生成四个 `ocservpilot-{server,agent}_<版本>_{amd64,arm64}.deb` 和仅含这四个文件名及摘要的 `SHA256SUMS`。五个文件上传为一个 Artifact，输出其 ID。
2. **验收**。复用 `first → select → retry → gate`。Debian 12/13、Ubuntu 22.04/24.04 各跑 amd64 和 arm64。初跑和重试按同一 ID 下载产物，校验摘要，在虚拟机内用 APT 安装本架构的包。测试探针单独编译，禁止重打 DEB。
3. **发布**。`release` 依赖 `lock` 和 `gate`。显式使用 `if: ${{ !cancelled() && needs.lock.result == 'success' && needs.gate.result == 'success' }}`，避免无需重试时跳过的 `retry` 连带跳过发布。只有本任务授予 `contents: write`。按构建输出的 ID 下载同一 Artifact，复核摘要，直接将五个文件发布到该标签的 GitHub Release。

八个环境全部通过才放行。验收报告与发布文件分开上传。无需跨工作流查询、候选登记或人工审批。

## 5. 验收改动

- `tests/acceptance/action.yml` 删除旧提交检出。`vm.sh` 和 `setup.sh` 同步替换 `old.tgz`、`new.tgz` 的构建、传输、检查和解压，保留独立的 ocserv 安装包 `package.deb`。
- `guest.py` 分开使用管理员入口和固定的 Agent 特权路径，分别验证 doctor、sudo 授权、采集及审计日志。`visudo` 检查已安装的 `/etc/sudoers.d/ocservpilot`，不再读取解压目录。
- `report.py` 同步修改基线选择、检查项、结果分类和报告校验。仅 `v0.1.0` 允许无上一版，从本版全新安装后执行 `apt install --reinstall ./包名.deb`。单列同版本重装与卸载后重装，保留前者的待传数据校验。首版不套用旧的提交差异检查，后续版本不可用同版本重装替代升级。
- 后续版本在构建任务中确定上一正式 Release 标签，排除草稿和预发布。各环境下载并校验上一版对应架构的两个 DEB，安装后先升级 Server 再升级 Agent。用 `dpkg-query` 核对升级前后的包版本。缺少基线、版本未递增或校验失败时中止发布。
- 服务运行时尝试升级（首版用同版本重装），确认操作失败、提示正确的停服命令、原进程及已安装版本不变。手动停服后重试应成功，服务保持停止且开机自启状态不变，另一角色不受影响。
- 所有版本验证卸载后重装、清除、Hook 保护、服务启停和自启状态、配置权限、节点世代、小时流量及补传。覆盖单角色、双角色共存、独立卸载、统一命令切换、固定特权路径、管理员初始化和两端 doctor。
- 在浏览器验收及 Token 轮换完成后再清除数据，验证直接 purge 与 remove 后 purge 均仅清除目标角色。清除结果纳入最终报告。
- 同步 `test_report.py`、Go 测试、README、部署手册、仓库协作规则和验收指南。

## 6. CLI 与维护脚本约定

- `postinst configure` 注册本包的 alternatives 候选，`prerm remove` 仅注销本包候选。自动模式下 Server 优先级 20、Agent 10，尊重手动选择。统一入口直接运行现有子命令，doctor 按角色校验和调用真实路径。同机两包按同一版本维护，分批升级期间按需直接调用对应角色程序。
- 按 [Debian 维护脚本调用顺序](https://www.debian.org/doc/debian-policy/ch-maintainerscripts.html)，旧包的 `prerm upgrade` 先运行，须保留服务、授权、Hook 和命令入口，以便新版拒绝升级后旧版仍可运行。
- `preinst upgrade` 在解包前读取本角色的 `ActiveState`，仅放行 `inactive` 和 `failed`。若服务正在运行，提示执行 `sudo systemctl stop ocservpilot-server` 或 `sudo systemctl stop ocservpilot-agent` 中对应的命令并以非零状态退出。升级脚本不停止、启动或重启服务，不改变开机自启状态。
- 包内提供默认 JSON 模板，`postinst` 仅在配置缺失时创建，已有配置校验权限后保留。角色数据目录归对应账户和组所有，权限 `0700`。Agent 断线队列为 `root:ocservpilot 0770`。
- Agent 的 `prerm remove` 在停服和注销候选前检查 `OCSERV_CONF` 指定的主配置（默认 `/etc/ocserv/ocserv.conf`）。直接引用尚存或未显式确认时拒绝移除。解除全部引用并使配置生效后执行 `sudo env HOOK_DETACHED=yes apt remove ocservpilot-agent`，直接 purge 同样检查。升级不触发卸载保护。
- Agent 的 sudoers 和 Hook 随角色移除，不能作为 remove 后仍保留的配置文件。卸载后再 purge 时仅由 `postrm purge` 清除本角色 JSON、默认数据目录及对应队列，不依赖仍有程序、sudo 或 ocserv。
