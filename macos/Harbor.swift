import Combine
import SwiftUI
import UniformTypeIdentifiers

@MainActor final class AppDelegate: NSObject, NSApplicationDelegate {
    let model = HarborModel()
    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate(ignoringOtherApps: true)
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard !model.stop() else { return .terminateNow }
        let alert = NSAlert()
        alert.messageText = "系统代理尚未恢复"
        alert.informativeText = "退出可能导致无法上网。请在“系统设置 → 网络 → 代理”中关闭指向 Harbor 的网页代理和安全网页代理。"
        alert.addButton(withTitle: "返回 Harbor")
        alert.addButton(withTitle: "仍然退出")
        return alert.runModal() == .alertFirstButtonReturn ? .terminateCancel : .terminateNow
    }
}

@main
struct MacApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) var delegate
    var body: some Scene {
        Window("Harbor", id: "harbor") {
            Dashboard(model: delegate.model)
                .task { _ = RuleStorage.issue }
                .onOpenURL { delegate.model.read($0) }
        }
        .windowStyle(.hiddenTitleBar)
        .windowResizability(.contentSize)
        .commands {
            CommandGroup(replacing: .newItem) {
                Button("导入配置…") { delegate.model.openFile() }.keyboardShortcut("o")
            }
            CommandGroup(replacing: .help) {
                Button("Harbor 使用指南") { delegate.model.modal = .help }
            }
        }
    }
}

extension Color {
    static let ink = Color(red: 0.06, green: 0.16, blue: 0.275)
    static let subtle = Color(red: 0.33, green: 0.42, blue: 0.53)
    static let ocean = Color(red: 0.08, green: 0.36, blue: 0.92)
    static let foam = Color(red: 0.94, green: 0.965, blue: 1)
    static let tide = Color(red: 0.02, green: 0.58, blue: 0.50)
    static let hairline = Color(red: 0.86, green: 0.895, blue: 0.94)
}

struct Dashboard: View {
    @ObservedObject var model: HarborModel
    @State private var forget = false
    @State private var reset = false
    @State private var edit: DeviceEdit?
    @State private var copied = false
    @State private var hovered = false
    @State private var scanningResult: String?
    @State private var cameraFailed = false
    @State private var confirmProxy = false
    private let timer = Timer.publish(every: 1, on: .main, in: .common).autoconnect()

    var body: some View {
        HStack(spacing: 0) {
            Overview(model: model)
            VStack(alignment: .leading, spacing: 0) {
                HStack {
                    Picker("模式", selection: $model.serving) {
                        Text("客户端").tag(false)
                        Text("服务端").tag(true)
                    }.labelsHidden().pickerStyle(.segmented).frame(width: 186)
                        .disabled(!model.canChange)
                    Spacer()
                    Button { model.modal = .help } label: {
                        Label("使用指南", systemImage: "questionmark.circle")
                    }.buttonStyle(.plain).foregroundStyle(Color.ocean)
                }.frame(height: 32)
                if model.serving { server } else { client }
            }
            .padding(.horizontal, 32).padding(.top, 32).padding(.bottom, 26)
            .frame(width: 480, height: 552, alignment: .topLeading)
            .background(.white)
        }
        .frame(width: 840, height: 552)
        .ignoresSafeArea(.container, edges: .top)
        .foregroundStyle(Color.ink).tint(.ocean)
        .preferredColorScheme(.light)
        .onReceive(timer) { _ in model.refresh() }
        .onDrop(of: [UTType.fileURL], isTargeted: $hovered) { providers in
            guard let item = providers.first else { return false }
            item.loadDataRepresentation(forTypeIdentifier: UTType.fileURL.identifier) { data, _ in
                if let data, let url = URL(dataRepresentation: data, relativeTo: nil) {
                    DispatchQueue.main.async { model.read(url) }
                }
            }
            return true
        }
        .sheet(item: $edit) { value in DeviceEditor(edit: value, reload: model.reloadDevices) }
        .sheet(item: $model.modal, onDismiss: {
            if let text = scanningResult { scanningResult = nil; model.inspect(text) }
            if cameraFailed { cameraFailed = false; model.notice = "无法使用摄像头，请检查相机权限，或选择二维码图片。" }
        }) { sheet in
            SheetView(sheet: sheet) { text in
                scanningResult = text
                cameraFailed = text == nil
            }
        }
        .alert("Harbor", isPresented: Binding(get: { model.notice != nil }, set: { if !$0 { model.notice = nil } })) {
            Button("知道了") { model.notice = nil }
        } message: { Text(model.notice ?? "") }
        .alert(model.target == nil ? "连接这台设备？" : "替换当前配置？",
               isPresented: Binding(get: { model.review != nil }, set: { if !$0 { model.review = nil } }),
               presenting: model.review) { item in
            Button("保存并连接") { model.save(item, connect: true) }
            Button("仅保存") { model.save(item) }
            Button("取消", role: .cancel) {}
        } message: { item in
            Text("服务端 \(item.target.endpoint)\n请确认这是你的设备。\(model.useTUN ? "系统 TUN 将按所选策略处理 IPv4 流量，需要管理员授权。" : "本地代理将按所选策略处理连接。")")
        }
        .alert("移除这台 Mac 的连接配置？", isPresented: $forget) {
            Button("移除", role: .destructive) { model.save(nil) }
            Button("取消", role: .cancel) {}
        }
        .alert("重置服务端密钥？", isPresented: $reset) {
            Button("重置", role: .destructive) { model.resetKeys() }
            Button("取消", role: .cancel) {}
        } message: { Text("将清空已有设备并重建四份默认配置。全部旧配置立即失效。") }
        .alert("启用系统代理？", isPresented: $confirmProxy) {
            Button("启用") { model.setSystem(true) }
            Button("取消", role: .cancel) {}
        } message: { Text("当前网络的 HTTP 和 HTTPS 代理将指向 \(model.local)。断开或正常退出时会恢复。系统可能要求管理员授权。") }
    }

    private var client: some View {
        Group {
            HStack {
                Text("连接目标").font(.system(size: 17, weight: .semibold))
                Spacer()
                if model.target != nil {
                    Menu("管理") {
                        Button("重新扫码") { model.modal = .scanner }.disabled(!model.canChange)
                        Button("导出 Clash Verge 配置…") { let host = model.target?.address.split(separator: ".").last.flatMap { Int($0) } ?? 2
                            model.export(Client(id: host - 2, name: ""), native: false) }
                        Button("移除配置…", role: .destructive) { forget = true }.disabled(!model.canChange)
                    }.fixedSize()
                }
            }.frame(height: 24).padding(.top, 17).padding(.bottom, 10)
            HStack(spacing: 14) {
                Tile(icon: model.connected ? "checkmark.shield.fill" : "wifi", color: model.connected ? .tide : .ocean)
                VStack(alignment: .leading, spacing: 5) {
                    Text(model.target?.endpoint ?? "等待添加服务端").font(.system(size: 15, weight: .semibold))
                        .textSelection(.enabled)
                    Text(model.target.map { "WireGuard  ·  " + $0.address } ?? "在手机的 macOS 一行点“导出”")
                        .font(.system(size: 12)).foregroundStyle(Color.subtle)
                }
                Spacer()
                if model.target != nil {
                    Button { model.modal = .scanner } label: { Image(systemName: "qrcode.viewfinder").font(.title2) }
                        .buttonStyle(.plain).foregroundStyle(Color.ocean).help("重新扫码").disabled(!model.canChange)
                }
            }.padding(.horizontal, 17).frame(height: 80)
                .background(Color.foam, in: RoundedRectangle(cornerRadius: 16))
            if model.connected {
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Label("隧道测试", systemImage: "waveform.path.ecg").font(.headline)
                        Spacer()
                        if !model.useTUN {
                            Button("测试 Google") { model.check(google: true) }
                                .help("通过当前本地代理向 www.google.com 发起一次 HTTPS 请求")
                                .disabled(model.checking).controlSize(.large)
                        }
                        Button("测试连接") { model.check() }
                            .disabled(model.checking).controlSize(.large)
                    }
                    Text(model.checkResult).foregroundStyle(Color.subtle)
                    Text(model.useTUN ? "harbor.test" : "harbor.test  ·  www.google.com/generate_204").font(.system(size: 12, design: .monospaced)).foregroundStyle(Color.tide)
                }
                .padding(.horizontal, 18).frame(height: 120)
                .background(Color.tide.opacity(0.065), in: RoundedRectangle(cornerRadius: 16))
                .padding(.top, 13)
            } else if model.stats.running && model.useTUN {
                VStack(spacing: 10) {
                    ProgressView().controlSize(.small)
                    Text(model.status).font(.headline)
                    Text(model.tunnel.phase == "authorization" ? "请在 macOS 系统窗口中授权创建临时网络接口" : "保持服务端运行，连接成功后可测试隧道")
                        .font(.system(size: 12)).foregroundStyle(Color.subtle)
                }
                .frame(maxWidth: .infinity).frame(height: 120)
                .background(Color.foam, in: RoundedRectangle(cornerRadius: 16)).padding(.top, 13)
            } else {
                fileDrop
            }
            Spacer(minLength: 8)
            ProxyPolicyPicker(locked: !model.canChange)
            HStack {
                Text("接入方式").font(.system(size: 16, weight: .semibold))
                Spacer()
                Picker("接入方式", selection: $model.useTUN) {
                    Text("本地代理").tag(false)
                    Text("系统 TUN").tag(true)
                }.labelsHidden().pickerStyle(.segmented).frame(width: 208)
                    .disabled(!model.canChange)
                    .help("断开连接后可切换模式")
            }.frame(height: 32).padding(.bottom, 6)
            if model.useTUN { tunSettings } else { proxySettings }
        }
    }

    private var tunSettings: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: "network").foregroundStyle(Color.ocean)
                Text("IPv4  ·  TCP / UDP").font(.system(size: 13, weight: .medium))
                Spacer()
                if !model.tunnel.interface.isEmpty {
                    Text(model.tunnel.interface).foregroundStyle(Color.tide)
                }
                Text("DNS  10.66.0.1").font(.system(size: 12, design: .monospaced)).foregroundStyle(Color.subtle)
            }.frame(height: 46)
            Divider()
            HStack(spacing: 10) {
                Image(systemName: model.connected ? "checkmark.shield" : "shield.lefthalf.filled")
                    .font(.system(size: 17)).foregroundStyle(model.connected ? Color.tide : Color.ocean)
                VStack(alignment: .leading, spacing: 4) {
                    Text(model.connected ? "系统路由已接管，无需开启系统代理" : "连接时需管理员授权，请先断开其他 VPN")
                        .font(.system(size: 13, weight: .medium))
                    Text("局域网直连，IPv6 可能直连。断开后恢复路由和 DNS。")
                        .font(.system(size: 12)).foregroundStyle(Color.subtle)
                }
            }.padding(.top, 13)
        }
    }

    private var proxySettings: some View {
        VStack(spacing: 0) {
            HStack(spacing: 5) {
                Text("HTTP / HTTPS").font(.system(size: 12, weight: .medium)).foregroundStyle(Color.subtle)
                Text("127.0.0.1:").font(.system(size: 14, design: .monospaced))
                TextField("端口", text: $model.proxyPort).textFieldStyle(.roundedBorder)
                    .font(.system(size: 14, design: .monospaced)).frame(width: 74)
                    .disabled(!model.canChange).help("断开后可修改代理端口")
                Spacer()
                Button {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(model.local, forType: .string)
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false }
                } label: { Label(copied ? "已复制" : "复制地址", systemImage: copied ? "checkmark" : "doc.on.doc") }
                    .buttonStyle(.plain).foregroundStyle(Color.ocean)
            }.frame(height: 46)
            Divider()
            HStack {
                VStack(alignment: .leading, spacing: 5) {
                    Text("系统代理").font(.system(size: 14, weight: .medium))
                    Text(model.systemOn ? "断开后自动恢复原设置" : model.connected ? "打开后，遵循系统代理的应用将使用所选策略" : "连接成功后可开启，默认仅供手动设置代理的应用使用")
                        .font(.system(size: 12)).foregroundStyle(Color.subtle).lineLimit(1).minimumScaleFactor(0.85)
                }
                Spacer()
                Toggle("系统代理", isOn: Binding(get: { model.systemOn }, set: {
                    if $0 { confirmProxy = true } else { model.setSystem(false) }
                })).toggleStyle(.switch).labelsHidden().disabled(!model.systemOn && !model.connected)
            }.padding(.top, 15)
        }
    }

    private var fileDrop: some View {
            Button { model.openFile() } label: {
                VStack(spacing: 8) {
                    Image(systemName: "tray.and.arrow.down").font(.system(size: 23, weight: .medium))
                    Text(model.loading ? "正在读取…" : "选择文件或拖到这里").font(.system(size: 14, weight: .medium))
                    Text("支持 .conf、Harbor YAML 和二维码图片").font(.system(size: 12)).foregroundStyle(Color.subtle)
                }.foregroundStyle(Color.ocean).frame(maxWidth: .infinity).frame(height: 120)
                    .background(hovered ? Color.foam : .white, in: RoundedRectangle(cornerRadius: 16))
                    .overlay(RoundedRectangle(cornerRadius: 16).strokeBorder(hovered ? Color.ocean : Color.ocean.opacity(0.35),
                            style: StrokeStyle(lineWidth: 1.3, dash: [5, 4])))
                    .contentShape(Rectangle())
            }.buttonStyle(.plain).disabled(!model.canChange).padding(.top, 13)
    }

    private var server: some View {
        Group {
            HStack {
                Text("服务地址").font(.system(size: 17, weight: .semibold))
                Spacer()
                DeviceCountBadge(count: model.stats.connectedDevices)
            }.padding(.top, 23).padding(.bottom, 10)
            HStack(spacing: 10) {
                Picker("网络", selection: $model.selected) {
                    if model.addresses.isEmpty { Text("无可用网络").tag("") }
                    ForEach(model.addresses) { nic in Text(nic.ip + "  ·  " + nic.name).tag(nic.id) }
                }.labelsHidden()
                Text("UDP").font(.caption).foregroundStyle(Color.subtle)
                TextField("端口", text: $model.serverPort).frame(width: 75)
            }.controlSize(.large).disabled(model.stats.running)
            HStack {
                Text("客户端配置").font(.system(size: 17, weight: .semibold))
                Spacer()
                Button("＋ 添加设备") { edit = DeviceEdit() }.buttonStyle(.plain).foregroundStyle(Color.ocean)
                Button("重置密钥…") { reset = true }.buttonStyle(.plain).foregroundStyle(Color.subtle)
                    .disabled(!model.canChange)
            }.padding(.top, 27).padding(.bottom, 10)
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(model.devices) { peer in
                        HStack(spacing: 12) {
                            Tile(icon: peer.icon, color: peer.kind == .android ? .tide : .ocean)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(peer.title).lineLimit(1).font(.system(size: 14, weight: .semibold))
                                Text(peer.detail)
                                    .foregroundStyle(Color.subtle).font(.system(size: 12))
                            }
                            Spacer()
                            if model.stats.recent(peer.id) { Text("已握手").foregroundStyle(Color.tide).font(.caption) }
                            if peer.kind != .windows {
                                Button { model.showQR(peer) } label: { Image(systemName: "qrcode").font(.system(size: 17)) }
                                    .buttonStyle(.plain).foregroundStyle(Color.ocean).help("显示配置二维码")
                            }
                            Menu("导出") {
                                if peer.kind != .windows { Button("Harbor 配置 (.conf)…") { model.export(peer, native: true) } }
                                if peer.kind != .ios { Button(peer.app + " (.yaml)…") { model.export(peer, native: false) } }
                            }.frame(width: 74).disabled(model.network == nil)
                            Button { edit = DeviceEdit(device: peer) } label: {
                                Image(systemName: "ellipsis").frame(width: 24, height: 32).contentShape(Rectangle())
                            }.buttonStyle(.plain).help("管理" + peer.title)
                        }.frame(height: 61)
                        if peer.id != model.devices.last?.id { Divider().padding(.leading, 54) }
                    }
                }
            }.onAppear { model.reloadDevices() }
            Label("每行配置仅供一台设备使用，请勿转发二维码或私钥。", systemImage: "lock")
                .font(.system(size: 12)).foregroundStyle(Color.subtle)
        }
    }
}

struct Tile: View {
    let icon: String
    let color: Color
    var body: some View {
        Image(systemName: icon).font(.system(size: 19, weight: .medium)).foregroundStyle(color)
            .frame(width: 42, height: 42).background(color.opacity(0.09), in: RoundedRectangle(cornerRadius: 13))
    }
}
