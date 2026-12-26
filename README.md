# Harbor · macOS、Android 和 iOS 的 WireGuard 服务端与客户端

在 Mac、Android 手机或 iPhone 上运行 Harbor，Mac、Windows 电脑、Android 设备和 iPhone 都可以通过同一 Wi-Fi 或手机热点接入，使用服务端的默认网络访问互联网。同一个安装包提供“服务端”和“客户端”两种模式。Mac 版 1.9.1 支持系统 TUN 和本地 HTTP/HTTPS 代理两种接入方式，并兼容旧版手机导出的配置。Android 使用系统前台服务。iPhone 提供网络时需要保持应用在前台，连接另一台手机时使用系统 VPN 扩展。无需手机 root、越狱或配置系统级 IP 转发。

<img src="docs/mac-client.png" width="680" alt="Harbor Mac 版客户端"/>

<img src="docs/android.png" width="270" alt="Android 上的 Harbor 服务"/> <img src="docs/ios.png" width="270" alt="iOS 上的 Harbor 服务"/>

<img src="docs/android-client.png" width="270" alt="Android 上的 Harbor 扫码连接入口"/> <img src="docs/ios-client.png" width="270" alt="iPhone 上的 Harbor 扫码连接入口"/>

上图来自本机与模拟器联调。请使用自己设备显示的地址。

## 客户端代理策略

macOS 1.9.1、Android 1.8.1 和带 Packet Tunnel 扩展的 iOS 1.8.1 共用同一套规则引擎。升级保留原来的 WireGuard 身份、代理模式、自定义规则和订阅。仍在使用旧版默认模板的客户端会自动切换到新版内置规则。规则和订阅保存在各客户端，服务端无需升级。iPhone 个人签名版配合独立 WireGuard 时，路由仍由 WireGuard 控制。

- **全局代理** 是首次安装的默认模式，Harbor 接管的 IPv4 流量都走隧道。Mac 上选本地代理时，只有使用该 HTTP/HTTPS 代理的应用受影响。需要系统范围接入时，另选 **系统 TUN**。
- **规则代理** 按顺序匹配，命中第一条即停止。内置规则先拦截广告，再让局域网、国内域名和国内 IP 直连，其余走代理。未写 `MATCH` 时默认走代理，代理失败不会自动改成直连。

### 使用内置规则

1. 断开当前连接，进入 **客户端 → 代理策略**，选择 **规则代理** 后重新连接。首次使用无需导入文件、填写地址或下载列表。
2. 在 **规则与订阅 → 订阅与更新** 查看当前来源、上次更新和下次检查时间。点 **立即更新** 可在连接中刷新三份列表。默认每天检查一次。内置规则更新只更换数据，匹配顺序和代理出口保持不变。
3. 如需从自定义规则切回内置规则，先移除自定义订阅地址，再在“规则”页点 **使用内置 → 保存并启用**。该操作会替换本机规则，可先导出备份。

三份 [MetaCubeX](https://github.com/MetaCubeX/meta-rules-dat) 列表的初始数据已打包进各客户端。安装包内的广告域名、国内域名和国内 IP 网段分别来自 `geosite/category-ads-all.list`、`geosite/cn.list` 和 `geoip/cn.list`。对应的原始文件在 [core/builtin](core/builtin)，来源及许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。只有全部下载并通过校验后才会替换，更新失败或离线重启会继续使用最后可用的版本。

### 自定义规则和订阅

1. 在 **客户端 → 代理策略 → 规则与订阅** 粘贴 YAML 或导入文件。[示例配置](docs/Harbor-Mihomo.yaml) 用显式的 `rule-providers` 声明广告列表，可以单独调整它的更新间隔。
2. 也可以进入 **订阅与更新**，粘贴可信的公网 HTTPS 地址。选“配置”会使用远程 YAML 的 `rules` 和 `rule-providers`。清空地址并保存即可恢复之前已保存的本机规则。选域名、IP 网段或混合规则集时，另选命中后代理、直连或拒绝。该集合优先匹配，未命中继续匹配本机规则。若本机 YAML 已引用多个规则集，订阅地址可留空。
3. 点 **保存并启用**。下载及校验全部成功后应用会切换到规则代理。重新连接即可。预览输入域名或 IPv4，点 **检查**。预览不发起网络请求，依赖 IP 解析、协议或端口的判断需要实际连接。
4. 默认每天检查，可改成每小时、每 6 小时、每周，或关闭自动更新。各规则集的正数 `interval` 按秒独立计算，最低 60 秒。连接中可点 **立即更新**。新规则对新连接生效，已建立的连接保持原路径。更新失败保留上次可用的全部规则，自动更新开启时约 15 分钟后重试。

<img src="docs/mac-rules.png" width="340" alt="Mac 的 Mihomo 规则与预览"/> <img src="docs/mac-subscriptions.png" width="340" alt="Mac 的规则订阅与自动更新"/> <img src="docs/android-subscriptions.png" width="175" alt="Android 的内置规则与更新"/>

启动和运行中会检查是否到期。Mac 需运行 Harbor，iOS 需应用或规则隧道在运行。Android 还会注册系统定时任务，省电和后台限制可能延后检查。运行规则隧道的进程会通过该隧道下载，其他情况下使用系统网络。订阅未随应用打包的列表时，首次保存需要网络可访问订阅源。支持 ETag 和 Last-Modified 条件请求。

### 兼容范围

按 [Mihomo 路由规则](https://wiki.metacubex.one/config/rules/) 和[规则集合](https://wiki.metacubex.one/config/rule-providers/)格式编写。以下示例可以离线使用。

```yaml
rules:
  - DOMAIN,ads.example.org,REJECT
  - DOMAIN-SUFFIX,example.org,DIRECT
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - MATCH,Harbor
```

- 支持 `DOMAIN`、`DOMAIN-SUFFIX`、`DOMAIN-KEYWORD`、`DOMAIN-REGEX`（Go 正则）、`DOMAIN-WILDCARD`、`IP-CIDR`、`DST-PORT`、`NETWORK`、`RULE-SET`、`GEOSITE`、`GEOIP`、`MATCH`。按需使用 `no-resolve`。国际化域名请使用 Punycode。保留 `IP-CIDR6` 写法，当前只转发 IPv4。暂不支持进程匹配、逻辑组合、子规则和脚本。
- `DIRECT` 直连，`REJECT` 和 `REJECT-DROP` 均拒绝连接。Harbor 只有一个代理出口。`Harbor`、旧写法 `PROXY`、`Harbor-WireGuard` 及完整 YAML 已声明的节点和组名统一映射到当前隧道。只提取分流规则，不导入节点凭据、DNS、监听端口等设置。未知策略或不支持的规则会提示错误。
- 支持 `http` 和 `inline` 类型的 `rule-providers`，可用 `domain`、`ipcidr`、`classical`，支持 YAML、文本以及域名和网段的 MRS。地理规则从 [MetaCubeX](https://github.com/MetaCubeX/meta-rules-dat/tree/meta/geo) 对应名称的列表更新，`GEOIP,private` 使用本地判断。未提供的分类会报错。主规则使用 UTF-8，最大 512 KiB、2 万条，旧逐行格式 512 条。最多引用 64 个集合，共 35 万条，单个下载最大 8 MiB，合计 16 MiB。
- 订阅可改变直连和拒绝策略。仅支持可通过公网 IPv4 访问的 HTTPS 地址，不读取本地路径或自定义请求头。导出的是 YAML 规则片段，可能带有含令牌的订阅链接，请妥善保管。在 Clash Verge / Mihomo 中使用时，需把片段合并到相应配置，确保存在同名的 `Harbor` 出口或改成所需组名。单独导出 WireGuard 或服务端的 Clash 配置不带客户端订阅。

Harbor 的域名解析经过隧道，`harbor.test` 和网关 `10.66.0.1` 始终走隧道。私网直连请使用 IP 地址。TUN 和手机 VPN 遇到同一 IP 对应不同域名策略时，可在 `198.18.0.0/15` 内生成会话专用地址，避免共享 IP 的域名互相覆盖。应用自带加密 DNS、缓存地址或直接访问 IP 时，可能只能匹配 IP 和兜底规则。已由系统更具体路由直连的地址、未被接管的流量和 IPv6 不受这些规则控制。换策略后请重新打开已有的连接。

## 在 Mac 上使用 Harbor

解压 `Harbor-macOS.zip`，将 `Harbor.app` 放到“应用程序”中打开。支持 macOS 13 及以上版本，包含 Apple 芯片和 Intel 两种架构。当前为本地签名的开发版本，未做 Apple 公证。

### 用 Mac 连接手机

1. 加入同一 Wi-Fi 或手机热点。在手机的 Harbor 中启动服务，选择 **macOS → 导出 → 显示二维码**。iPhone 作为服务端时请保持应用在前台。
2. 在 Mac 上打开 Harbor，选择 **客户端**，在 **接入方式** 中选 **系统 TUN** 或 **本地代理**。已有连接请先断开。默认使用本地代理，应用会记住你的选择。
3. 点 **扫码连接**，允许使用摄像头，将二维码置于画面中央。也可以把 `Harbor-macOS.conf`、二维码图片或旧版 Harbor 导出的原始 `Harbor-macOS.yaml` 拖进窗口。仅接受为 macOS 导出的 Harbor 配置。
4. 核对目标地址，点 **保存并连接**。配置保存在 Mac 登录钥匙串中。已有配置可直接点击左侧连接按钮。Mac 版 Harbor、Clash Verge 和其他使用这份配置的应用共用一个身份，请勿同时连接。

### 系统 TUN

<img src="docs/mac-tun.png" width="680" alt="Mac 上选择系统 TUN，准备连接手机"/>

先断开其他 VPN 和 TUN，关闭其他应用的系统代理。选择 **客户端 → 接入方式 → 系统 TUN**，点 **连接系统 TUN**。如果尚未导入配置，可直接扫码。Harbor 先检查路由并等待 WireGuard 握手，随后由 macOS 提示管理员授权。授权后创建临时的 `utun` 接口。无需设置系统代理，也不用改手机端配置。

- 互联网 IPv4 的 TCP 和 UDP 默认经隧道转发。直连网段和其他更具体的路由仍有优先权。已建立的连接可能需要重新打开。服务端仅支持 IPv4，IPv6、指定物理网卡的流量以及部分应用自己的 DNS 可能直连。断开后系统恢复原有网络。
- 连接期间添加指向隧道接口的 `0.0.0.0/1` 和 `128.0.0.0/1` 两条路由，并以临时 DNS 配置使用 `10.66.0.1`。服务端必须在当前直连的局域网内。第一台 Mac 的默认隧道地址为 `10.66.0.2`，实际地址见“连接目标”。不覆盖已有默认路由或 Wi-Fi 的持久 DNS 配置。
- 看到“TUN 已连接”后点 **测试连接**，检查系统 DNS 和内置测试页。也可在终端执行 `curl --noproxy '*' http://harbor.test/`。返回 `Harbor VPN connected` 表示测试页可达。可用 `route -n get 1.1.1.1` 确认出站网卡与窗口中的 `utun` 编号相同。
- 网络组件只负责本次连接的接口、路由和 DNS。WireGuard 私钥留在普通用户进程内。应用不安装常驻特权服务。断开、退出或握手长时间失效后，应用关闭接口与临时 DNS 会话，后续流量可直接访问网络。若授权被取消或路由设置失败，检查系统提示后重试。

### 本地代理

仅对使用代理的应用生效。握手后按需开启 **系统代理** 并确认授权，也可只在所需应用中设置 HTTP 和 HTTPS 代理。默认主机为 `127.0.0.1`，端口为 `17890`，断开时可改。其他应用、UDP 和其他 DNS 请求可能直连。点 **测试连接** 可通过本机代理检查服务端测试页。点 **测试 Google** 会通过同一代理向 `https://www.google.com/generate_204` 发送一次 HTTPS 请求。返回 204 表示当前策略可以访问 Google，无需开启系统代理。若规则匹配直连，成功并不代表 Google 经过手机。

排查浏览器问题时，可以先单独测试本地代理。下面使用 Mac 版 Harbor 的默认端口，两个请求都明确指定该代理。测试页应返回 `Harbor VPN connected`，Google 连通性检测应返回 `204`。如果两项都成功而浏览器仍然无法访问，请检查浏览器是否使用系统代理，或为浏览器单独配置本地代理。

```sh
curl --noproxy '' -x http://127.0.0.1:17890 --max-time 10 http://harbor.test/
curl --noproxy '' -x http://127.0.0.1:17890 --max-time 15 -sS -o /dev/null -w '%{http_code}\n' https://www.google.com/generate_204
```

断开或正常退出会尝试恢复网络原有代理设置。若另一个应用已开启系统代理，请先在该应用中关闭。异常退出后可重新打开 Harbor 并关闭系统代理，或在“系统设置 → 网络 → 当前网络 → 详细信息 → 代理”检查两项网页代理。只有在它们仍指向 Harbor 时才关闭。

“管理”菜单可移除当前目标或导出 Clash Verge 配置。

### 用 Mac 提供网络

<img src="docs/mac-server.png" width="680" alt="Harbor Mac 版服务端"/>

切换到 **服务端**，选择局域网接口和 UDP 端口，点 **启动服务**。允许本地网络访问及防火墙入站连接。点相应平台的二维码图标给手机或另一台 Mac 扫描，或点“导出”生成独立配置文件。Windows 使用 Mihomo YAML。保持 Mac 唤醒和应用运行，切换网络后检查地址并重新导出。

## 在手机上安装和接入

1. **安装 Harbor**。Android 9 及以上的 64 位设备可安装 `Harbor-Android.apk`。从旧版升级到 1.8.1 时请使用同一签名直接覆盖安装，保留原服务端和客户端的密钥。iPhone 需要 iOS 16 或以上，在 Mac 上解压 `Harbor-iOS.zip`，用 Xcode 打开其中的 `Harbor.xcodeproj`，为 Harbor 与 HarborTunnel 两个目标选择同一个支持 Network Extensions、App Groups 和 Keychain Sharing 的签名团队，再运行到手机。[iPhone 安装步骤](docs/安装到iPhone.md)
2. **连接网络**。让客户端与手机加入同一个 Wi-Fi，或让客户端加入手机热点。切到“服务端”，点 Harbor 右上角的设置，选择对应网络的手机私有 IPv4 地址。使用手机热点时通常选与客户端默认网关一致的地址。默认监听 UDP 51820，端口可改为 1024 到 65535。
3. **导出配置**。点客户端名称旁的“导出”，将对应的文件私下传给那台设备。Mac、Android 和 iPhone 也可直接扫码。每台设备分配独立的密钥和隧道地址，可以同时在线。每份只供一台设备使用，切勿上传到公开订阅服务。升级后仍可使用原配置。
4. **点“启动服务”**。iPhone 需要允许本地网络访问，运行时应用会保持亮屏，锁屏或切到后台会停止服务。Android 允许通知后可以从通知栏停止服务。部分系统的省电策略可能中断服务。

### 按设备管理密钥

Android 1.6.1、iOS 1.6.0 和 macOS 1.7.0 的服务端支持同一平台的多台设备同时连接。第一次启动会为 macOS、Windows、Android 和 iOS 各准备一份配置。升级会保留已有配置。

1. 在 **服务端 → 客户端配置** 点 **添加设备**，选择平台并填写设备名称。可以重复选择同一个平台。未填写名称时按平台和编号显示。
2. 从新设备所在行导出配置。第二份 Mac 文件名为 `Harbor-macOS-2.conf`。两台 Mac 的默认隧道地址分别是 `10.66.0.2` 和 `10.66.0.6`。导出文件名使用平台和编号，重命名不会改变文件名。
3. 点设备右侧的 **•••** 可以重命名、更换密钥或移除设备。重命名保留现有连接。换钥会立即使该设备的旧配置失效，需要重新导出。移除后，旧密钥失效，后续设备即使分配到同一地址也会使用新密钥。其他设备可继续使用。
4. 每个平台可用 63 个独立地址，总计 252 个。新增设备使用新版 Harbor 客户端，或导入相应的 Clash、Mihomo、WireGuard 配置。旧版 Harbor 客户端仍可使用原来的配置。修改设备列表后，旧版服务端无法读取新版设备列表，请保留新版。

### 查看已连接的设备数

在 Android、iPhone 或 Mac 的 **服务端** 页面，查看“服务地址”右侧的 **已连接 N 台**。界面每秒更新，数字与下方的握手状态一致。服务停止时立即归零。

WireGuard 没有即时断开通知。最近 3 分钟内完成过握手的一份客户端配置计为一台，断开后最多 3 分钟才从总数中移除。同一份配置在多台设备上使用也只计一次。同一平台下的不同设备按各自的密钥分别计数。

### 两台手机都用 Harbor

1. 在提供网络的手机上选 **服务端 → 启动服务**。根据另一台手机的系统，点 Android 或 iOS 旁的 **导出 → 显示二维码**。
2. 另一台手机打开 Harbor，选 **客户端 → 扫一扫**，允许使用相机，对准服务端显示的配置二维码。首次使用也可以点 **扫码连接**。若已有二维码图片或 `.conf` 文件，点 **导入文件** 选择它。只接受 Harbor 的移动端 WireGuard 配置，安装包下载码不能用来连接。
3. 核对服务端地址，点 **保存并连接**，按系统提示授权。也可以点 **仅保存**，稍后在首页点 **连接 VPN**。显示“VPN 已连接”表示已有 WireGuard 握手。打开 `http://harbor.test/` 验证，再测试外部网站。
4. 可从首页断开连接，Android 也能从通知栏断开。要切换身份、移除或替换配置，请先断开连接。每部手机保存一个连接目标，导入私钥在 Android 上通过 Keystore 加密，在 iOS 上保存在仅与隧道扩展共享的钥匙串组中。
5. 首次握手等待约 20 秒。首次超时或连接中断后长时间无法重新握手，Harbor 会断开 VPN，设备恢复原有网络。地址、端口或密钥变动后请重新导入。

**设备分配**  每一行代表一台设备。Android 行的 Harbor 和 Clash Meta 共用一个身份，iOS 行的 Harbor 和 WireGuard 也共用一个身份。不要在两台设备上同时使用同一行的二维码和文件。二维码与配置含私钥，应仅在自己的设备之间传递。仅转发 IPv4，IPv6 可能走本地网络。

### 也可以用 iPhone 上的 WireGuard 官方应用

在作为客户端的 iPhone 上安装免费的 [WireGuard 官方应用](https://apps.apple.com/app/wireguard/id1441195209)。作为客户端时无需安装 Harbor 或用 Xcode 签名。

1. 在提供网络的 Android 手机或 iPhone 上打开 Harbor，启动服务，点 **iOS → 导出 → 显示二维码**。
2. 在客户端 iPhone 的 WireGuard 中点 **+ → 扫描二维码**，扫描服务端屏幕。将隧道命名为 Harbor，保存，允许添加 VPN 配置并打开开关。
3. 在 Safari 打开 `http://harbor.test/`，看到 `Harbor VPN connected` 后再访问外部网站。

也可选择“导出配置 (.conf)”，将 `Harbor-iOS.conf` 私下传到 iPhone 的“文件”中，打开 WireGuard，点 **+ → 导入配置或压缩包** 选择该文件。两种方式共用同一把私钥，选择一种即可。二维码只在本机生成，请勿公开展示、截图或转发。地址或端口改变后，替换旧隧道配置，或更新其 Endpoint。

iOS 配置将 IPv4 默认路由指向隧道，DNS 使用 `10.66.0.1`。IPv6 流量可能仍走本地网络。WireGuard 客户端不需要设置系统代理或选择代理组。

### 在 Clash 客户端导入

macOS 使用 Clash Verge 或 Android 使用 Clash Meta 时，请在导出菜单里选择 YAML。Harbor 内置客户端使用 .conf 或二维码。

| 设备和应用 | 导出的文件 | 操作 |
| --- | --- | --- |
| macOS · Clash Verge / Verge Rev | `Harbor-macOS.yaml` | 将文件拖到[“订阅”页](https://www.clashverge.dev/guide/profile.html)并选中。原版 Clash Verge 1.3.8 选择 Clash Meta 内核，Verge Rev 使用 Mihomo。打开系统代理。 |
| Windows · Mihomo 客户端 | `Harbor-Windows.yaml` | 在配置或订阅页导入本地文件，启用配置并打开系统代理。 |
| 另一台 Android · Clash Meta for Android | `Harbor-Android.yaml` | 点“配置 → + → 文件 → 浏览文件”。点 `Configuration.yaml` 旁的 ⋮ → 导入，选择下载的 YAML，返回上一页保存。选中配置，启动并允许 VPN 连接。 |

使用规则模式，并在代理页确认 `Harbor` 组选中了 `Harbor-WireGuard`。电脑上的系统代理只影响遵循代理设置的应用。要接管更多应用和 UDP 流量，可开启客户端 TUN 并授予所需权限。

<details>
<summary>查看 Clash Meta for Android 导入后的代理页</summary>

<img src="docs/clash-meta-android.png" width="270" alt="Clash Meta for Android 中已选中 Harbor-WireGuard"/>

</details>

### 验证连接

在客户端通过代理打开 `http://harbor.test/`，显示 `Harbor VPN connected` 表示隧道已连通。再访问外部 HTTPS 网站确认手机可以出网。两台设备同用一个路由器时，公网出口地址可能相同。

也可以用命令行做验证。客户端若覆盖了本地混合端口，请将 7890 换成实际值。

macOS 终端

```sh
curl -x http://127.0.0.1:7890 http://harbor.test/
curl -x http://127.0.0.1:7890 -I https://example.com/
```

Windows PowerShell

```powershell
curl.exe -x http://127.0.0.1:7890 http://harbor.test/
curl.exe -x http://127.0.0.1:7890 -I https://example.com/
```

## 范围与排障

- 服务使用选中的私有 IPv4 地址，只接收同一子网的 WireGuard 数据包。未做公网监听、端口映射或远程中继。Wi-Fi 和热点需允许客户端直接访问手机的 UDP 端口。访客网络、客户端隔离、部分热点实现和防火墙可能阻止直连。
- Android 已连接上游 VPN 时，如果 Mac 只发送数据且一直等待握手，请将 Android 服务端更新到 1.5.1 或更高版本并重新启动服务。部分 VPN 的路由会接管发往同一局域网的回包。新版让发给局域网客户端的 WireGuard 回包沿接收接口返回，转发的互联网请求和 DNS 仍使用手机的默认网络。上游 VPN 的应用分流设置决定 Harbor 的出站流量是否经过它。地址、端口和密钥未变时，无需重新扫码。
- 若亮屏时正常，锁屏一段时间后连 `http://harbor.test/` 也打不开，唤醒后立即恢复，请检查手机对 Harbor 的后台运行限制。测试用的 vivo 手机上，长按 Harbor 图标进入 **应用信息 → 电量 → 后台耗电管理**，选择 **允许后台耗电**。这会增加耗电，用完请停止服务。无需关闭全机省电策略。
- Wi-Fi 和移动数据同时开启时，转发连接沿用手机默认路由。连接 Wi-Fi 不会强制使用蜂窝数据。使用热点时留意套餐流量和电量。
- 转发 IPv4 TCP、UDP。未实现 IPv6、ICMP 或完整的局域网互访。不要用 ping 判断连通性。Clash 的默认规则使常用私网地址在客户端直连，隧道内部的 10.66.0.1 除外。DNS 通过隧道向 10.66.0.1 请求 IPv4 地址，交由手机系统解析。应用自带 DNS、直连规则和未被客户端接管的流量可能不经过手机。
- 界面流量按手机端 WireGuard 收发字节统计，含握手和协议开销。“近期已握手”表示过去 180 秒内有成功握手。导入配置后要先发起访问才会出现流量。
- 无握手时核对手机地址、端口、客户端规则模式、本地网络权限与网络隔离。手机地址或端口变化后，重新导出并替换配置。仅测试页正常时，检查手机自身能否联网。实际分流以客户端最终生效的配置为准，注意客户端的覆写设置。
- 服务端密钥留在设备上，Android 通过 Keystore 保护存储密钥，iOS 使用本机钥匙串。若单台设备的配置泄露，请更换该设备的密钥或移除它。重置全部密钥会清空设备列表并重建四份默认配置，所有旧配置都将失效。
- 建议在可信的局域网内使用。WireGuard 加密的区间为客户端到手机，手机到目标网站的连接仍依赖 HTTPS 等应用协议。

## 从源码构建

使用 Go 1.26.1 或兼容版本。Go 模块和版本锁定位于 `core/go.mod`、`core/go.sum`。界面分别使用 Java 和 SwiftUI，底层通过 C 接口调用 wireguard-go 和 gVisor 的用户态网络栈。

### macOS

在安装 Xcode、Go 和命令行工具的 Mac 上运行 `./scripts/package-macos.sh`。脚本先编译并签名临时网络组件，将其 SHA-256 写入连接核心，再编译 arm64 与 x86_64，打包产物位于 `dist/Harbor-macOS.zip`。默认使用 ad hoc 签名，可用环境变量 `HARBOR_MAC_SIGN` 指定签名身份。

### Android

在 macOS 或 Linux 下准备 JDK 17、Android SDK 36、Build Tools 35.0.0、NDK 26.3.11579264。设置 `JAVA_HOME`、`ANDROID_HOME`，使用其他 NDK 时还需要设置 `ANDROID_NDK_HOME`。确保 JDK 17 的 bin 目录在 PATH 中。支持 arm64-v8a 与 x86_64。

```sh
cd android
./gradlew assembleDebug
./gradlew assembleRelease
cd ..
./scripts/sign-apk.sh
```

调试包在 `android/app/build/outputs/apk/debug/`。签名脚本用本地生成的安装密钥将非调试版输出到 `dist/Harbor-Android.apk`，需要 OpenSSL、keytool 和 Android Build Tools。保管好本机的 `.local-signing/`，更新同一安装包需要同一把签名密钥。签名材料不放入 Git 或源码压缩包。正式发布请配置自己的签名流程。

### iOS

源码目录内的 `ios/Harbor.xcodeproj` 已生成。直接用 Xcode 打开，构建阶段会调用 `scripts/native.sh`。选择 Apple 芯片模拟器或已签名的 iPhone 运行。重新生成工程文件时，在 ios 目录运行 `xcodegen generate`。如需生成独立的预编译 Xcode 工程，在项目根目录运行 `./scripts/package-ios.sh`，需要 XcodeGen。独立压缩包已带原生静态库，使用该包安装时无需 Go。

### 测试

```sh
cd core
go vet ./...
go test ./...
MIHOMO=/path/to/mihomo go test -v -count=1 -run TestMihomo
```

竞态检测可在 x86_64 上运行 `go test -race ./...`。目前锁定的 gVisor 版本在 ARM64 上启用竞态检测时可能卡住。装有 Rosetta 的 Apple 芯片 Mac 可运行 `GOARCH=amd64 CGO_ENABLED=1 go test -race ./...`。这个问题涉及仅在 `-race` 下编译的汇编代码，发行包不包含它。

默认测试使用回环地址、真实 WireGuard 客户端和本地 TCP/UDP 回显服务，不依赖外部网站。设置 MIHOMO 后会启动三个独立的 Clash 内核实例和一个使用 iOS 配置的 WireGuard 测试客户端，验证隧道 DNS、HTTP 和四份配置的握手状态。

代理策略测试覆盖订阅校验、定时更新、离线回退、Mihomo MRS 解析、同 IP 多域名分流、匹配顺序、拒绝规则、HTTP/CONNECT、TCP 和 UDP、移动端数据包桥接以及模拟 Mac TUN。Android 模拟器已验证预览、重启保留策略、系统 VPN 两种模式和私网直连。

多设备版测试覆盖原密钥迁移、同平台多设备、重命名、单独换钥、移除和重新添加、在线增删及双 Mac 并发访问。全局 TUN 使用模拟数据包接口验证，未修改真机系统路由。

Android、iOS 1.5.2 和 macOS 1.6.1 增加服务端设备计数。使用四个独立的 WireGuard 客户端验证计数从 0 增至 4，并测试 180 秒过期边界。Android 模拟器验证了接入一台、停服归零和切换客户端模式。Mac 独立测试窗口验证了三个身份依次接入。iOS 模拟器已验证初始计数。

Android 1.5.1 在开启上游 VPN 的 Android 17 真机上完成了同一 Wi-Fi 测试。使用 Mac 版 Harbor 1.6 已保存的配置重连，经本地代理访问隧道测试页返回 200，Google 连通性检测返回 204，HTTPS 首页在重定向后返回 200。在 vivo 上为 Harbor 允许后台耗电后，锁屏期间每隔 25 秒检测一次，共 8 轮。内置测试页、Google 连通性检测与 Google 香港首页的 24 次请求全部符合预期。在 Mac 上开启系统代理后，Chrome 也通过了内置测试页和 Google 首页实测。此次测试未覆盖手机热点、整夜待机和 Mac 全局 TUN 模式。

1.6 在 Mac 上验证了 TUN 模式选择、已有 TUN 时的冲突提示、本地代理与服务端回归。通过模拟 Darwin 数据包接口测试真实 WireGuard 握手、DNS、HTTP、UDP、取消连接和网络组件完整性校验。测试时这台 Mac 已存在接管全局路由的 TUN，未实际执行管理员授权和系统路由、DNS 的切换及回收。

1.5 在 Apple 芯片的 Mac 上通过应用测试程序验证客户端和服务端窗口、启动服务、生成二维码、导入图片及配置文件、钥匙串保存与移除、WireGuard 握手、代理转发和内置测试页。应用连接到本机独立运行的 Harbor 服务核心。系统代理仅测试设置合并与恢复逻辑，未改动本机网络。未实测 Mac 摄像头、Intel 真机和两台设备之间的热点访问。

1.4 在 Android 模拟器验证了两种方式。通过虚拟相机扫码，或从文件中选择二维码图片，核对服务地址、点“保存并连接”并允许系统 VPN 授权，两次均完成 WireGuard 握手，隧道内测试页均返回 HTTP 200。误选安装包下载码时，原有配置不变。iPhone 模拟器已测试拒绝相机权限后的提示、导入二维码图片、保存并发起连接、移除配置。iOS 真机目标已通过未签名构建。iPhone 系统 VPN 连接与两台手机面对面扫码仍需真机验证。

1.3 在 Android 模拟器覆盖安装，实测从文件导入、系统 VPN 授权、WireGuard 握手、隧道内 DNS 和 HTTP、断开后切换服务端并启停。客户端连接到宿主机上的 Harbor 服务核心。在 iPhone 模拟器实测应用切换、从“文件”选择配置、保存和移除。系统 VPN 扩展已通过未签名真机目标构建，数据包桥接使用回环测试验证。尚未验证 iPhone 真机授权与路由、两台真机扫码和热点直连。

1.2 在 Android 模拟器验证了 1.1 覆盖升级、二维码展示和 .conf 文件保存。在 iPhone 模拟器验证了二维码识别与 .conf 文件导出，两种内容逐字节一致。用 [WireGuard 苹果端源码](https://git.zx2c4.com/wireguard-apple/) 中的解析器读取两端配置，通过用户态 WireGuard 客户端分别接入两个模拟器，内部测试页和外部 HTTPS 均返回 200。Android 模拟器通过宿主机 UDP 映射接入，iPhone 模拟器使用“模拟器本机”地址。未在真机上测试 iOS 系统 VPN 授权、路由或热点直连。

1.1 的兼容性验证覆盖以下场景。

- macOS 上分别运行 [Clash Verge 1.3.8](https://github.com/zzzgydi/clash-verge/releases/tag/v1.3.8) 和 [Clash Verge Rev 2.6.0](https://github.com/clash-verge-rev/clash-verge-rev/releases/tag/v2.6.0) 随附的内核，通过宿主机 UDP 端口映射连接 Android 模拟器中的 Harbor。升级前后导出的 macOS 配置都通过了隧道内测试页和外部 HTTPS 请求。未测试 Mac 图形界面。
- 在 Android 模拟器的 [Clash Meta for Android 2.11.38](https://github.com/MetaCubeX/ClashMetaForAndroid/releases/tag/v2.11.38) 中实际导入配置、启用 VPN 并连接宿主机上的 Harbor 服务核心。代理页显示 Harbor-WireGuard，内部测试页和外部 HTTPS 请求均成功。
- iOS 模拟器此前通过“模拟器本机”地址完成测试页和外部 HTTPS 验证，绑定 Mac 的 Wi-Fi 地址时未完成握手。1.1 通过模拟器构建和真机目标未签名编译。尚未验证真实手机上的 Wi-Fi 和热点直连，或原生 Windows 客户端。

参考 [Android VPN 开发指南](https://developer.android.com/develop/connectivity/vpn)、[Apple 网络扩展配置说明](https://developer.apple.com/documentation/xcode/configuring-network-extensions)、[Mihomo WireGuard 配置](https://wiki.metacubex.one/config/proxies/wg/)、[Apple 本地网络权限说明](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy)、[Android 前台服务类型](https://developer.android.com/develop/background-work/services/fgs/service-types)。第三方许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。
