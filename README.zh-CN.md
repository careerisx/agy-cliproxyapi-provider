# agy-cliproxyapi-provider

[English](README.md) · 简体中文

用自己的 Google 账号登录 Antigravity，然后在接入 CPA 的客户端里选择 `agy/` 模型。第一次使用，只需在面板里完成三步：**安装插件 → 指定 `agy` 程序 → 登录 Google**。

**开始前**，请在运行 CPA 的机器或容器中单独安装 Google 官方的 Antigravity CLI（`agy`），并使用支持动态库插件的 CPA v8。账号页支持从 agy 1.1.11 起查询额度。以下账号登录步骤适用于 Linux 和 macOS。如果 CPA 运行在 Windows 上，请参阅[手动添加账号](docs/reference.zh-CN.md#手动添加账号)。[Google 官方 CLI 安装入口](https://antigravity.google/product/antigravity-cli)

## 1. 在 CPA 安装 agy-cliproxyapi-provider

**首次上架需要官方商店合并收录 PR。** GitHub Releases 仅提供 Linux amd64 安装包，其他平台可按下方步骤源码构建。截图使用的是改名前的界面。已经能在「已安装」里看到 agy-cliproxyapi-provider 的用户可直接跳到第 2 步。[官方插件目录](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store/blob/main/registry.json) · [项目 Releases](https://github.com/careerisx/agy-cliproxyapi-provider/releases)

打开 CPA 管理面板，在侧栏点 **插件 → 商店**，搜索 `agy-cliproxyapi-provider`。核对插件 ID `agy-cliproxyapi-provider` 和仓库 `careerisx/agy-cliproxyapi-provider`，点右侧 **安装**。CPA 如弹出第三方插件确认框，按提示输入仓库名并确认。

![CPA 商店中的插件条目，右侧是安装按钮](docs/images/zh-install.png)

<details>
<summary><strong>商店里搜不到？当前可以这样手动安装</strong></summary>

Linux amd64 可从同一个 Release 下载 `agy-cliproxyapi-provider_<版本>_linux_amd64.zip` 和 `checksums.txt`。校验并解压后，将动态库复制到插件目录。其他平台可在与 CPA **操作系统和 CPU 架构一致**的环境中源码构建，需要 Go 1.23 或更高版本、Make 和 C 编译器。

```sh
git clone https://github.com/careerisx/agy-cliproxyapi-provider.git
cd agy-cliproxyapi-provider
make build
```

把生成的 `agy-cliproxyapi-provider.so`（Linux）、`agy-cliproxyapi-provider.dylib`（macOS）或 `agy-cliproxyapi-provider.dll`（Windows）复制到 CPA 的插件目录，默认是 `plugins/`。Docker 部署请复制到挂载给容器的插件目录。重启 CPA，回到 **插件 → 已安装**，找到并启用 agy-cliproxyapi-provider。

如果页面显示插件系统已停用，在 **配置面板 → 源码** 中把 `plugins` 下的 `enabled` 设为 `true` 并保存。Linux 的 `no-plugin` 构建需要先换成支持动态库插件的 CPA。

</details>

从 `cpa-agy-relay` 升级时，替换旧动态库，并将 `plugins.configs` 下的旧配置键迁移至 `agy-cliproxyapi-provider`。已有 `agy-relay` 账号可继续使用。若客户端仍使用 `agy-relay/` 模型名，设置 `model_prefix: "agy-relay"` 即可沿用。

## 2. 在「已安装」里指定 `agy`

打开 **插件 → 已安装**，找到 **agy-cliproxyapi-provider**，打开右侧启用开关，然后点同一行的**齿轮（编辑配置）**。

![CPA 已安装插件列表，蓝框标出插件的编辑配置齿轮](docs/images/zh-edit-plugin.png)

在 **配置字段 → `binary_path`** 中填写 **`agy` 可执行文件的完整路径**。例如，程序安装在 `/opt/agy/bin/` 下，就填 **`/opt/agy/bin/agy`**。如果 CPA 本来就能通过 `PATH` 找到 `agy`，保留默认值即可。点右下角 **保存**，其他字段可以先用默认值。

![插件配置中填写 binary_path，右下角是保存按钮](docs/images/zh-agy-path.png)

找不到路径时，在运行 CPA 的环境中执行 `command -v agy`。Docker 部署可运行 `docker exec <CPA容器名> sh -c 'command -v agy'`。如果没有输出，请确认 CLI 的安装位置；填入容器内可以执行的文件路径。`workdir` 初次登录可以留空。ACP 会话使用独立临时目录。

使用 Docker 或 Oh My CPA 时，建议将 `accounts_dir` 和 CPA 的 `auth-dir` 挂载为同级目录，避免 CPA 把 `agy` 的内部 JSON 文件识别为账号。参见[目录配置与迁移](docs/reference.zh-CN.md#多账号管理)。

## 3. 在账号页登录 Google

使用同一站点的 CPA 管理面板，并在登录面板时勾选 **记住密码**，这样插件账号页才能读取管理登录信息。

1. 在左侧打开 **agy-cliproxyapi-provider accounts**，点 **添加账号**。
2. 点 **打开 Google 登录页**，选择要接入的 Google 账号。要用另一个浏览器登录，也可以点 **复制链接**。
3. 复制 Google 显示的**授权码**，回到账号页，粘贴到 **授权码或回调地址**，点 **添加**。

![账号页中的 Google 登录按钮、授权码输入框和添加按钮，图中使用示例登录链接](docs/images/zh-google-login.png)

**看到账号出现在列表里并显示「已启用」，就可以用了。** 客户端继续使用原来的 CPA 地址和 API 密钥，模型选 `agy/default` 即可发出第一条消息。要选具体型号，刷新客户端的模型列表，或查看 CPA 的 `/v1/models`，选择该账号提供的 `agy/` 模型。

省略 `model_prefix` 时使用 `agy`。如需直接使用模型名，可在插件配置中设置 `model_prefix: ""`，此时默认模型的 ID 为 `default`。

## 更多用法

- [API 请求示例、图片和工具调用](docs/reference.zh-CN.md#发送请求)
- [推理强度和全部配置项](docs/reference.zh-CN.md#推理强度)
- [多账号管理](docs/reference.zh-CN.md#多账号管理) · [额度查询](docs/reference.zh-CN.md#用量与额度) · [会话续接](docs/reference.zh-CN.md#继续会话)
- [工具调用的零用量和耗时指标](docs/reference.zh-CN.md#怎样判断零用量) · [启用批量调用](docs/reference.zh-CN.md#多工具交付)
- [ACP 长提示词分段](docs/reference.zh-CN.md#acp-如何发送长提示词) · [通过 MCP 提供客户端工具](docs/reference.zh-CN.md#通过-mcp-提供客户端工具)

agy-cliproxyapi-provider 基于 CLIProxy Antigravity 独立维护，使用 MIT 许可证。[上游项目](https://github.com/adeebahmad01/cliproxy-antigravity) · [贡献指南](CONTRIBUTING.md) · [许可证](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES.md)
