import Combine
import SwiftUI
import UniformTypeIdentifiers

@main
struct HarborApp: App {
    @Environment(\.scenePhase) private var phase
    @StateObject private var engine = Engine()

    var body: some Scene {
        WindowGroup {
            Dashboard(model: engine)
                .preferredColorScheme(.light)
                .task { _ = RuleStorage.issue }
                .onChange(of: phase) { value in
                    if value != .active { engine.qrImage = nil }
                    if value == .background && engine.stats.running {
                        engine.stop()
                        engine.message = "应用已进入后台，服务已停止。请重新启动并保持前台运行。"
                    }
                    if value == .active { engine.refresh() }
                }
        }
    }
}

extension Color {
    static let ink = Color(red: 0.065, green: 0.16, blue: 0.28)
    static let ocean = Color(red: 0.09, green: 0.37, blue: 0.88)
    static let muted = Color(red: 0.39, green: 0.465, blue: 0.565)
    static let surface = Color(red: 0.9529, green: 0.9686, blue: 0.9882)
    static let mint = Color(red: 0, green: 0.58, blue: 0.47)
}

private struct Panel: ViewModifier {
    func body(content: Content) -> some View {
        content.padding(.horizontal, 18)
            .background(.white, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
            .shadow(color: .ink.opacity(0.045), radius: 12, y: 5)
    }
}

private struct Dashboard: View {
    @ObservedObject var model: Engine
    @StateObject private var vpn = VPNClient()
    @State private var settings = false
    @State private var importFile = false
    @State private var scanning = false
    @State private var scanned: String?
    @State private var cameraFailed = false
    @State private var forget = false
    private var state: Stats { vpn.mode ? vpn.stats : model.stats }
    @State private var help = false
    @State private var peer: Client?
    @State private var edit: DeviceEdit?
    private let timer = Timer.publish(every: 1, on: .main, in: .common).autoconnect()

    private var page: some View {
        GeometryReader { geo in
            let top = geo.safeAreaInsets.top
            let width = geo.size.width
            let height = top + min(248, max(235, width * 0.63))
            ScrollView(showsIndicators: false) {
                VStack(spacing: 0) {
                    ZStack(alignment: .topLeading) {
                        Image(uiImage: UIImage(named: "coast.png")!).resizable().frame(width: width, height: height + 65)
                            .offset(y: -top).accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 0) {
                            bar
                            Spacer()
                            control
                            Spacer().frame(height: 38)
                        }
                        .padding(.horizontal, 24)
                        .frame(height: height - top)
                    }
                    .frame(height: height - top, alignment: .top)
                    VStack(spacing: 0) {
                        HStack(spacing: 16) {
                            metric("已接收", "arrow.down", state.received, .ocean)
                            Divider().frame(height: 38)
                            metric("已发送", "arrow.up", state.sent, .mint)
                        }.frame(height: 70).modifier(Panel())
                        if vpn.mode { clientPage } else { serverPage }
                    }
                    .padding(.horizontal, 18)
                }.frame(width: width)
            }
            .background(alignment: .top) {
                Color.surface.ignoresSafeArea()
                    .overlay(alignment: .top) {
                        Color(red: 0.785, green: 0.906, blue: 1).frame(height: top).ignoresSafeArea()
                    }
            }
            .scrollClipCompat()
        }
        .foregroundStyle(Color.ink)
        .tint(.ocean)
        .buttonStyle(.plain)
        .onReceive(timer) { _ in
            model.refresh()
            vpn.refresh()
            if vpn.active && model.stats.running { model.stop() }
        }
        .onChange(of: vpn.message) { message in
            if let message { model.message = message; vpn.message = nil }
        }
    }

    private var imports: some View {
        page
        .fileImporter(isPresented: $importFile, allowedContentTypes: [.data]) { result in
            if case let .success(url) = result { vpn.read(url) }
        }
        .sheet(isPresented: $scanning, onDismiss: {
            if let scanned { vpn.review(scanned); self.scanned = nil }
            else if cameraFailed {
                cameraFailed = false
                model.message = "无法使用相机，请检查权限或从“导入文件”选择二维码图片。"
            }
        }) {
            NavigationStack {
                Scanner { text in
                    scanned = text
                    cameraFailed = text == nil
                    scanning = false
                }
                .overlay(alignment: .bottom) {
                    Text("对准 Harbor 服务端的配置二维码")
                        .font(.subheadline.weight(.medium)).foregroundStyle(.white)
                        .padding(.horizontal, 18).padding(.vertical, 12)
                        .background(.black.opacity(0.7), in: Capsule()).padding(.bottom, 36)
                }
                .navigationTitle("扫一扫").navigationBarTitleDisplayMode(.inline)
                .toolbar { Button("取消") { scanning = false } }
            }
        }
        .alert(vpn.profile == nil ? "连接这台设备？" : "替换现有 VPN 配置？",
               isPresented: Binding(get: { vpn.pending != nil }, set: { if !$0 { vpn.pending = nil } }),
               presenting: vpn.pending) { text in
            Button("保存并连接") { vpn.save(text, connect: true) }
            Button("仅保存") { vpn.save(text) }
            Button("取消", role: .cancel) {}
        } message: { text in
            Text("服务端 \(Profile.inspect(text)?.endpoint ?? "")\n连接后，IPv4 流量将按所选策略处理，DNS 经此设备解析。请仅导入自己信任的配置。")
        }
        .alert("移除本机的客户端配置？", isPresented: $forget) {
            Button("移除", role: .destructive) { vpn.save(nil) }
            Button("取消", role: .cancel) {}
        }
    }

    var body: some View {
        imports
        .sheet(isPresented: $settings) { Settings(model: model, show: $settings) }
        .sheet(isPresented: $help) { Guide() }
        .sheet(item: $model.share, onDismiss: model.clearExport) { file in Share(url: file.url) }
        .sheet(isPresented: Binding(get: { model.qrImage != nil }, set: { if !$0 { model.qrImage = nil } })) {
            if let image = model.qrImage {
                WireGuardCode(image: image)
            }
        }
        .sheet(item: $edit) { value in DeviceEditor(edit: value, reload: model.reloadDevices) }
        .alert("导出配置", isPresented: Binding(get: { peer != nil }, set: { if !$0 { peer = nil } })) {
            Button("取消", role: .cancel) {}
            if let peer, peer.kind != .windows {
                Button("显示二维码") { model.showQR(peer) }
                Button("导出配置 (.conf)") { model.export(peer, native: true) }
                if peer.kind != .ios { Button("导出 \(peer.app) (.yaml)") { model.export(peer) } }
            } else if let peer {
                Button("继续导出") { model.export(peer) }
            }
        } message: {
            if peer?.kind == .mac {
                Text("使用 Mac 版 Harbor 扫码或导入 .conf。Clash Verge 请选择 YAML。两种方式共用同一身份，请勿同时连接。")
            } else if peer?.kind == .ios || peer?.kind == .android {
                Text("在另一台 Harbor 切到客户端，扫码或导入 .conf 文件。配置含私钥，仅供一台设备使用，请勿公开。")
            } else if let peer {
                Text("用于 \(peer.platform) 的 \(peer.app)。文件含私钥，仅发送到自己的设备，每份配置限一台设备使用。")
            }
        }
        .alert("Harbor", isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button("知道了") { model.message = nil }
        } message: { Text(model.message ?? "") }
    }

    @ViewBuilder private var serverPage: some View {
        section("服务地址", deviceCount: model.stats.connectedDevices)
        Button { settings = true } label: {
            HStack(spacing: 13) {
                tile("wifi", .ocean)
                VStack(alignment: .leading, spacing: 5) {
                    Text(model.current.map { "\($0.ip):\(String(model.port))" } ?? "等待网络连接")
                        .font(.system(size: 17, weight: .semibold)).minimumScaleFactor(0.8).lineLimit(1)
                    Text(model.current.map { "\($0.title)  ·  WireGuard / UDP" } ?? "连接 Wi-Fi 或打开个人热点")
                        .font(.system(size: 13)).foregroundStyle(Color.muted)
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(Color.muted.opacity(0.65))
            }.frame(height: 66).contentShape(Rectangle())
        }.modifier(Panel())
        section("客户端配置", guide: true)
        VStack(spacing: 0) {
            Button { edit = DeviceEdit() } label: {
                Label("添加设备", systemImage: "plus.circle").frame(maxWidth: .infinity, minHeight: 46)
            }
            ForEach(model.devices) { device in
                Divider().padding(.leading, 56)
                HStack(spacing: 6) {
                    client(device)
                    Button { edit = DeviceEdit(device: device) } label: {
                        Image(systemName: "ellipsis").frame(width: 36, height: 44).contentShape(Rectangle())
                    }.accessibilityLabel("管理" + device.title)
                }
            }
        }.modifier(Panel())
        Label("服务运行时请保持 Harbor 在前台", systemImage: "info.circle")
            .font(.system(size: 13)).foregroundStyle(Color.muted)
            .padding(.vertical, 13)
    }

    @ViewBuilder private var clientPage: some View {
        section("连接目标", guide: true)
        HStack(spacing: 12) {
            tile("wifi", .ocean)
            VStack(alignment: .leading, spacing: 5) {
                Text(vpn.profile?.endpoint ?? "等待添加服务端")
                    .font(.system(size: 16, weight: .semibold)).lineLimit(1).minimumScaleFactor(0.75)
                Text(vpn.profile.map { "WireGuard  ·  " + $0.address } ?? "扫描二维码或导入文件")
                    .font(.system(size: 13)).foregroundStyle(Color.muted)
            }
            Spacer(minLength: 0)
            if vpn.profile != nil && !vpn.active {
                Button("移除") { forget = true }.font(.system(size: 14)).foregroundStyle(Color.ocean)
            }
        }.frame(height: 78).modifier(Panel())
        section("代理策略")
        ProxyPolicyPicker(locked: vpn.active).modifier(Panel())
        section("添加配置")
        VStack(spacing: 0) {
            importRow("qrcode.viewfinder", "扫一扫", "扫描服务端二维码，确认后连接") { scanning = true }
            Divider().padding(.leading, 56)
            importRow("doc.text", "导入文件", "选择 .conf 文件或二维码图片") { importFile = true }
        }.modifier(Panel()).disabled(vpn.active).opacity(vpn.active ? 0.55 : 1)
        Text("两台手机连接同一 Wi-Fi 或服务端热点。\n在另一台 Harbor 的服务端，点 iOS 旁的“导出”。")
            .font(.system(size: 13)).foregroundStyle(Color.muted).lineSpacing(5)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 6).padding(.vertical, 14)
    }

    private func importRow(_ symbol: String, _ title: String, _ subtitle: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 12) {
                tile(symbol, .ocean)
                VStack(alignment: .leading, spacing: 5) {
                    Text(title).font(.system(size: 16, weight: .semibold))
                    Text(subtitle).font(.system(size: 13)).foregroundStyle(Color.muted)
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.system(size: 14)).foregroundStyle(Color.muted)
            }.frame(height: 74).contentShape(Rectangle())
        }
    }

    private var bar: some View {
        HStack(spacing: 8) {
            Image(systemName: "sailboat.fill").font(.system(size: 26)).foregroundStyle(Color.ocean)
            Text("Harbor").font(.system(size: 25, weight: .bold)).tracking(-0.7).lineLimit(1).minimumScaleFactor(0.7)
            Spacer(minLength: 0)
            HStack(spacing: 0) {
                modeButton("服务端", false)
                modeButton("客户端", true)
            }.padding(3).background(.white.opacity(0.65), in: Capsule())
            Button { if vpn.mode { help = true } else { settings = true } } label: {
                Image(systemName: vpn.mode ? "questionmark.circle" : "gearshape").font(.system(size: 21, weight: .medium))
                    .frame(width: 40, height: 40).background(.white.opacity(0.62), in: Circle())
            }.accessibilityLabel(vpn.mode ? "客户端帮助" : "服务设置")
        }.frame(height: 52)
    }

    private func modeButton(_ title: String, _ client: Bool) -> some View {
        Button {
            guard vpn.mode != client else { return }
            guard !model.stats.running && !vpn.active else {
                model.message = "请先停止服务或断开 VPN 再切换。"
                return
            }
            vpn.mode = client
        } label: {
            Text(title).font(.system(size: 13, weight: .semibold))
                .foregroundStyle(vpn.mode == client ? Color.white : Color.ink)
                .frame(width: 60, height: 32)
                .background(vpn.mode == client ? Color.ocean : .clear, in: Capsule())
                .contentShape(Capsule())
        }.accessibilityAddTraits(vpn.mode == client ? .isSelected : [])
    }

    private var control: some View {
        let on = vpn.mode ? vpn.active : model.stats.running
        let connected = vpn.mode ? vpn.stats.recent(0) : on
        let needsScan = vpn.mode && !on && vpn.profile == nil
        let action = vpn.mode ? (on ? "断开连接" : needsScan ? "扫码连接" : "连接 VPN") : (on ? "停止服务" : "启动服务")
        return VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Circle().fill(connected ? Color.mint : on ? Color.ocean : Color.muted).frame(width: 8, height: 8)
                Text(vpn.mode ? vpn.label : on ? "服务运行中" : "服务未启动").font(.system(size: 15, weight: .medium))
            }
            .padding(.leading, 2)
            Text(state.time).font(.system(size: 41, weight: .semibold).monospacedDigit())
                .tracking(-1.5).padding(.top, 4).padding(.bottom, 18)
            Button {
                if !vpn.mode { model.toggle() }
                else if needsScan { scanning = true }
                else { vpn.toggle() }
            } label: {
                Label(action, systemImage: needsScan ? "qrcode.viewfinder" : "power")
                    .font(.system(size: 17, weight: .semibold)).foregroundStyle(.white)
                    .frame(width: 151, height: 49).background(on ? Color.ink : .ocean, in: Capsule())
                    .shadow(color: Color.ocean.opacity(0.2), radius: 7, y: 4)
            }
        }
    }

    private func section(_ title: String, guide: Bool = false, deviceCount: Int? = nil) -> some View {
        HStack {
            Text(title).font(.system(size: 18, weight: .bold))
            Spacer()
            if let deviceCount { DeviceCountBadge(count: deviceCount) }
            if guide {
                Button { help = true } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "questionmark.circle")
                        Text("接入指南")
                    }.font(.system(size: 14, weight: .medium)).foregroundStyle(Color.ocean)
                }
            }
        }.padding(.horizontal, 5).padding(.top, 13).padding(.bottom, 8)
    }

    private func metric(_ title: String, _ icon: String, _ count: Int64, _ color: Color) -> some View {
        let unit = count < 1024 ? 0 : min(3, Int(log2(Double(count)) / 10))
        let number = Double(count) / pow(1024, Double(unit))
        return HStack(spacing: 11) {
            Image(systemName: icon).font(.system(size: 17, weight: .bold)).foregroundStyle(color)
                .frame(width: 35, height: 35).background(color.opacity(0.09), in: Circle())
            VStack(alignment: .leading, spacing: 4) {
                Text(title).font(.system(size: 13)).foregroundStyle(Color.muted)
                HStack(alignment: .firstTextBaseline, spacing: 4) {
                    Text(String(format: unit == 0 ? "%.0f" : "%.1f", number))
                        .font(.system(size: 21, weight: .semibold))
                    Text(["B", "KB", "MB", "GB"][unit]).font(.system(size: 14, weight: .medium))
                }.lineLimit(1).minimumScaleFactor(0.75)
            }
        }.frame(maxWidth: .infinity, alignment: .leading).padding(.leading, 4)
    }

    private func tile(_ icon: String, _ color: Color) -> some View {
        Image(systemName: icon).font(.system(size: 21, weight: .medium)).foregroundStyle(color)
            .frame(width: 43, height: 43).background(color.opacity(0.08), in: RoundedRectangle(cornerRadius: 14))
    }

    private func client(_ device: Client) -> some View {
        let recent = model.stats.recent(device.id)
        return Button { peer = device } label: {
            HStack(spacing: 13) {
                tile(device.icon, device.kind == .android ? .mint : device.kind == .windows ? .ocean : .ink)
                VStack(alignment: .leading, spacing: 5) {
                    Text(device.title).lineLimit(1).font(.system(size: 17, weight: .semibold))
                    HStack(spacing: 5) {
                        Circle().fill(recent ? Color.mint : Color.muted.opacity(0.48)).frame(width: 6, height: 6)
                        Text(device.detail + (recent ? " · 已握手" : device.kind != .windows ? "" : " · 未连接"))
                            .font(.system(size: 13)).lineLimit(1).minimumScaleFactor(0.78)
                    }.foregroundStyle(recent ? Color.mint : Color.muted)
                }
                Spacer()
                Label("导出", systemImage: device.kind != .windows ? "qrcode" : "square.and.arrow.up").labelStyle(CompactLabel())
                    .font(.system(size: 14, weight: .semibold)).foregroundStyle(Color.ocean)
                    .frame(width: 82, height: 36)
                    .background(Color.ocean.opacity(0.08), in: Capsule())
            }.frame(height: 60).contentShape(Rectangle())
        }
    }
}

private struct WireGuardCode: View {
    let image: UIImage
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 16) {
                    Text("在另一台 Harbor 切到“客户端”")
                        .font(.headline).foregroundStyle(Color.ink)
                    Text("点“扫一扫”，核对地址后保存并连接")
                        .font(.subheadline).foregroundStyle(Color.muted)
                    if phase == .active {
                        Image(uiImage: image).interpolation(.none).resizable().scaledToFit()
                            .frame(maxWidth: 320).privacySensitive()
                            .accessibilityLabel("WireGuard 配置二维码")
                    }
                    Label("二维码含私钥，请勿转发或公开展示", systemImage: "lock.fill")
                        .font(.footnote).foregroundStyle(Color.muted)
                }
                .multilineTextAlignment(.center)
                .frame(maxWidth: .infinity).padding(22)
            }
            .navigationTitle("Harbor · WireGuard").navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("完成") { dismiss() } }
        }
        .presentationDetents([.height(560), .large])
    }
}

private struct CompactLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 5) { configuration.icon; configuration.title }
    }
}

extension View {
    @ViewBuilder func scrollClipCompat() -> some View {
        if #available(iOS 17.0, *) { scrollClipDisabled() } else { self }
    }
}
