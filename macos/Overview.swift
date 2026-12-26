import SwiftUI

struct Overview: View {
    @ObservedObject var model: HarborModel
    private static let coast = Bundle.main.url(forResource: "coast", withExtension: "png").flatMap(NSImage.init(contentsOf:))
    private var action: String {
        if model.serving { return model.stats.running ? "停止服务" : "启动服务" }
        if model.stats.running { return model.useTUN && !model.connected ? "取消连接" : "断开连接" }
        if model.target == nil { return "扫码连接" }
        return model.useTUN ? "连接系统 TUN" : "连接服务端"
    }

    var body: some View {
        ZStack(alignment: .bottom) {
            Color(red: 0.785, green: 0.906, blue: 1)
            if let coast = Self.coast { Image(nsImage: coast).resizable().frame(width: 360, height: 335) }
            VStack(spacing: 0) {
                HStack(spacing: 9) {
                    Image(systemName: "sailboat.fill").font(.system(size: 28)).foregroundStyle(Color.ocean)
                    Text("Harbor").font(.system(size: 28, weight: .bold)).tracking(-0.9)
                }.padding(.top, 51)
                HStack(spacing: 8) {
                    Circle().fill(model.stats.running ? (model.serving || model.connected ? Color.tide : .orange) : Color.subtle)
                        .frame(width: 8, height: 8)
                    Text(model.status).font(.system(size: 14, weight: .medium))
                }.padding(.top, 30)
                Text(model.stats.time).font(.system(size: 49, weight: .semibold, design: .rounded))
                    .monospacedDigit().padding(.top, 3)
                Button { model.toggle() } label: {
                    Label(action, systemImage: !model.serving && !model.stats.running && model.target == nil ? "qrcode.viewfinder" : "power")
                        .font(.system(size: 16, weight: .semibold))
                        .frame(width: 174, height: 48).foregroundStyle(.white)
                        .background(model.stats.running ? Color.ink : Color.ocean, in: Capsule())
                        .contentShape(Capsule()).shadow(color: Color.ocean.opacity(0.19), radius: 7, y: 4)
                }.buttonStyle(.plain).padding(.top, 19)
                    .disabled(model.loading || (model.systemOn && !model.stats.running))
                Spacer()
                HStack(spacing: 0) {
                    metric(model.stats.received, "已接收", "arrow.down", .ocean)
                    Divider().frame(height: 33)
                    metric(model.stats.sent, "已发送", "arrow.up", .tide)
                }.frame(height: 68)
                    .background(.white.opacity(0.94), in: RoundedRectangle(cornerRadius: 18))
                    .shadow(color: Color.ink.opacity(0.05), radius: 7, y: 4)
                    .padding(.horizontal, 20).padding(.bottom, 22)
            }
        }.frame(width: 360, height: 552)
    }

    private func metric(_ value: Int64, _ name: String, _ symbol: String, _ tint: Color) -> some View {
        HStack(spacing: 9) {
            Image(systemName: symbol).font(.system(size: 15, weight: .medium))
                .frame(width: 30, height: 30).foregroundStyle(tint).background(tint.opacity(0.09), in: Circle())
            VStack(alignment: .leading, spacing: 3) {
                Text(name).font(.system(size: 11)).foregroundStyle(Color.subtle)
                Text(value == 0 ? "0 B" : ByteCountFormatter.string(fromByteCount: value, countStyle: .file))
                    .font(.system(size: 16, weight: .semibold)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.72)
            }.frame(minWidth: 65, alignment: .leading)
        }.padding(.horizontal, 8).frame(maxWidth: .infinity)
    }
}

struct SheetView: View {
    @Environment(\.dismiss) private var dismiss
    let sheet: Modal
    let scan: (String?) -> Void
    var body: some View {
        VStack(spacing: 18) {
            switch sheet {
            case .scanner:
                Text("扫码连接").font(.title2.bold())
                MacScanner { value in scan(value); dismiss() }
                    .frame(width: 512, height: 288).background(.black, in: RoundedRectangle(cornerRadius: 15))
                    .clipShape(RoundedRectangle(cornerRadius: 15))
                Text("请将手机上 macOS 一行的配置二维码对准摄像头。")
            case let .code(device, image):
                Text(device.title + " · Harbor").font(.title2.bold())
                Image(nsImage: image).resizable().interpolation(.none).frame(width: 365, height: 365)
                Text("在另一台 Harbor 选择“客户端 → 扫码连接”。\n二维码包含私钥，请勿公开或转发。")
                    .multilineTextAlignment(.center).lineSpacing(4)
            case .help:
                VStack(alignment: .leading, spacing: 16) {
                    Text("在 Mac 上使用 Harbor").font(.title2.bold())
                    section("连接手机", "加入同一 Wi-Fi 或手机热点。在手机上启动服务，点 macOS 旁的“导出 → 显示二维码”。在 Mac 上扫码并确认地址，也可拖入配置文件。")
                    section("代理策略", "全局代理将接管的流量送入隧道。规则代理按顺序选择代理、直连或拒绝。断开后可编辑，DNS 通过隧道解析。")
                    section("系统 TUN", "断开其他 VPN 和代理，在客户端选择系统 TUN，再连接并允许管理员授权。按所选策略处理互联网 IPv4 的 TCP 和 UDP，局域网保留直连。IPv6 可能直连。断开或退出会撤销临时网络设置。")
                    section("本地代理", "握手后启用系统代理，或在所需应用中填写 HTTP / HTTPS 代理地址。仅使用代理设置的应用受策略影响。")
                    section("验证连接", "点“测试连接”。也可在使用 TUN 或系统代理时，用 Safari 打开 http://harbor.test/。看到 Harbor VPN connected 说明隧道正常。")
                    section("让 Mac 提供网络", "切换到服务端，选择局域网地址并启动服务。让其他设备扫码或导入对应文件。最近 3 分钟内握手的每份配置计为一台。使用期间保持 Mac 唤醒、Harbor 运行。")
                }.frame(width: 408)
            }
            Button("关闭") { dismiss() }.keyboardShortcut(.cancelAction)
        }.padding(26).foregroundStyle(Color.ink).background(.white).preferredColorScheme(.light)
    }
    private func section(_ title: String, _ description: String) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).font(.headline)
            Text(description).lineSpacing(4).foregroundStyle(Color.subtle).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
        }
    }
}
