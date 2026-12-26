# 在 iPhone 上使用 Harbor 1.8.1

同一款 Harbor 可在首页切换服务端和客户端。两台设备通过同一 Wi-Fi 或手机热点连接。在一台设备上只能开启一种模式。

## 安装双模式应用

1. 把 Harbor-iOS.zip 完整解压到 Mac。压缩包包含 ARM64 真机和 Apple 芯片模拟器使用的静态库。用 Xcode 打开 Harbor.xcodeproj，无需另装 Go。
2. 在 Xcode 项目的 Build Settings 中搜索 HARBOR_ID。默认值为 app.harbor.vpn。如需独立包名，将它更改为自己的唯一标识，扩展会自动追加 .tunnel。覆盖安装原有 Harbor 时，保持原签名团队和原应用包名，以保留服务端密钥。
3. 分别打开 Harbor 与 HarborTunnel 两个目标，在 Signing & Capabilities 选择同一个支持 Network Extensions、App Groups 和 Keychain Sharing 的开发团队，勾选自动签名。两个目标都需要 Packet Tunnel 权限，共享的钥匙串组以 .tunnel 结尾。两个目标都启用同一个 App Group `group.$(HARBOR_ID).rules`，默认是 `group.app.harbor.vpn.rules`。该组用于共享订阅缓存和规则。应用自己的默认组另存服务端密钥。若团队没有相应权限，Xcode 无法生成该双模式版的真机签名。[Apple 网络扩展配置说明](https://developer.apple.com/documentation/xcode/configuring-network-extensions)
4. 连接并信任 iOS 16 或以上的 iPhone，按系统提示打开开发者模式。选择 Harbor 方案和这台手机，按 ⌘R 安装。模拟器可检查界面和配置导入，系统 VPN 需在签名后的真机上运行。

## 用 iPhone 连接另一台 Harbor

1. 两台设备加入同一个 Wi-Fi，或让 iPhone 加入服务端手机的热点。
2. 在提供网络的手机上选择“服务端”，设置对应网络地址，点“启动服务”，在 iOS 行点“导出 → 显示二维码”。
3. 在 iPhone 上选择“客户端 → 扫一扫”，允许使用相机，对准服务端的配置二维码。首次使用也可点“扫码连接”。核对服务端地址后点“保存并连接”，允许添加系统 VPN 配置。若只想保存，点“仅保存”，稍后再点“连接 VPN”。也可以点“导入文件”，从“文件”中选择二维码图片或 Harbor-iOS.conf。仅导入自己信任的配置。
4. 显示“VPN 已连接”后，在 Safari 访问 http://harbor.test/，看到 Harbor VPN connected 再访问外部网站。系统 VPN 由隧道扩展运行。需要切回服务端时请先断开。
5. 若无法安装双模式版，也可在 iPhone 上使用 [WireGuard 官方客户端](https://apps.apple.com/app/wireguard/id1441195209)，点“+ → 扫描二维码”或“导入配置或压缩包”，保存后打开隧道。

## 选择客户端代理策略

双模式版在“客户端 → 代理策略”中选择“全局代理”或“规则代理”。默认全局代理，接管的 IPv4 流量经隧道转发。选择规则代理后，默认拦截广告，国内域名、国内 IP 和常用私网 IP 直连，其余走代理。三份 MetaCubeX 列表已内置，无需填订阅地址，离线也能使用。在“规则与订阅 → 订阅与更新”点“立即更新”，或选择自动更新间隔。

断开后点“规则与订阅”，可导入 Mihomo 的 YAML 文件，也可在“订阅与更新”粘贴可信的公网 HTTPS 地址。选择“配置”会使用远程 rules，保留已保存的本机规则。域名、IP 网段和混合规则集可分别选择代理、直连或拒绝。点“保存并启用”后重新连接 VPN。已声明的代理组统一使用当前 Harbor 隧道。

默认每天检查，应用或隧道运行时才会执行。也可在连接中立即更新。更新失败继续使用原规则。订阅地址可能含凭据，请勿分享含私有链接的规则文件。规则仅对 Harbor 的 VPN 扩展生效，个人签名版配合独立 WireGuard 时仍由 WireGuard 控制路由。

## 用 iPhone 提供网络

在“服务端”选择同一 Wi-Fi 或热点的私有 IPv4 地址。点“启动服务”，允许本地网络访问并保持 Harbor 在前台。锁屏或切到后台会停止服务。连接不同平台的设备时，分别导出对应的配置。

- macOS、Android 和 iOS 的 Harbor 客户端可直接扫码，或使用对应的 .conf 文件。
- Android 的 Clash Meta 可选“导出 Clash Meta (.yaml)”。在“配置 → + → 文件 → 浏览文件”中，点 Configuration.yaml 旁的 ⋮ → 导入，选择 Harbor-Android.yaml，返回保存并启用。
- macOS 的 Clash Verge 可将 Harbor-macOS.yaml 拖入“订阅”页。原版选择 Clash Meta 内核，Rev 使用 Mihomo。Windows 的 Mihomo 可导入 Harbor-Windows.yaml。启用规则模式和系统代理或 TUN。

同一行的二维码及文件共用一把私钥，限一台设备同时使用。切勿公开展示或转发。地址或端口变化后重新导入。当前仅转发 IPv4 TCP 和 UDP，IPv6 可能通过本地网络直连。握手超时会自动断开，设备将恢复原有网络。部分路由器和热点的设备隔离可能阻止直连。
