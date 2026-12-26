import SwiftUI

struct Share: UIViewControllerRepresentable {
    let url: URL
    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: [url], applicationActivities: nil)
    }
    func updateUIViewController(_ controller: UIActivityViewController, context: Context) {}
}

struct Settings: View {
    @ObservedObject var model: Engine
    @Binding var show: Bool
    @State private var port = ""
    @State private var selected = ""
    @State private var reset = false
    private var valid: Bool { (1024...65535).contains(Int(port) ?? 0) }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if model.interfaces.isEmpty {
                        Text("请连接 Wi-Fi 或打开个人热点").foregroundStyle(.secondary)
                    }
                    ForEach(model.interfaces) { option in
                        Button {
                            selected = option.id
                        } label: {
                            HStack {
                                Text(option.title)
                                Spacer()
                                Text(option.ip).foregroundStyle(.secondary)
                                if selected == option.id { Image(systemName: "checkmark") }
                            }
                        }
                    }
                    HStack {
                        Text("UDP 端口")
                        TextField("51820", text: $port).keyboardType(.numberPad)
                            .multilineTextAlignment(.trailing).foregroundStyle(valid ? Color.primary : .red)
                    }
                } header: { Text("监听地址") } footer: {
                    Text(model.stats.running ? "请先停止服务再修改设置。" : "选择客户端所在的网络。端口范围为 1024–65535，地址或端口变化后请重新导出配置。")
                }.disabled(model.stats.running)
                Section {
                    Button("重置全部密钥", role: .destructive) { reset = true }
                        .disabled(model.stats.running)
                } footer: {
                    Text("密钥保存在本机钥匙串。单台设备的配置泄露时，可点设备旁的“•••”单独更换密钥。")
                }
            }
            .navigationTitle("服务设置").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { show = false } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") {
                        if !model.stats.running, let value = Int(port) {
                            model.port = value
                            if model.interfaces.contains(where: { $0.id == selected }) { model.selection = selected }
                        }
                        show = false
                    }.disabled(!valid)
                }
            }
            .onAppear { selected = model.selection; port = String(model.port) }
            .alert("重置全部密钥？", isPresented: $reset) {
                Button("取消", role: .cancel) {}
                Button("重置", role: .destructive) { show = false; model.reset() }
            } message: { Text("将清空已有设备并重建四份默认配置。所有已导出的配置会立即失效。") }
        }
    }
}

struct Guide: View {
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        NavigationStack {
            List {
                Section("1  ·  连接网络") {
                    Text("让客户端连接同一 Wi-Fi 或本机热点。在设置里选对应地址，点相应设备旁的“导出”。配置含私钥，请勿公开。")
                }
                Section("2  ·  导入配置") {
                    Text("Harbor 内置客户端\n点 macOS、Android 或 iOS 旁的“导出 → 显示二维码”。另一台 Harbor 选“客户端 → 扫一扫”，核对服务端地址后点“保存并连接”。也可导入 .conf 文件或二维码图片。")
                    Text("iOS · WireGuard\n点“显示二维码”，在另一台 iPhone 的 WireGuard 中点 + → 扫描二维码。也可导入 Harbor-iOS.conf。保存后允许添加 VPN，开启隧道。仅转发 IPv4。")
                    Text("Mac · Clash Verge\n选择“导出 Clash Verge”，将 YAML 文件拖入“订阅”页并启用。原版请选择 Clash Meta 内核，Rev 使用 Mihomo。")
                    Text("Windows · Mihomo\n导入并启用 Windows 配置。")
                    Text("Android · Clash Meta\n打开“配置” → + → 文件 → 浏览文件。点 Configuration.yaml 旁的 ⋮ → 导入，选择 Harbor-Android.yaml。返回保存并选中配置，启动后允许 VPN。")
                }
                Section("3  ·  启动服务") {
                    Text("在 Harbor 点“启动服务”，允许本地网络访问并保持前台。使用 Clash 时选规则模式，确认 Harbor 组选中 Harbor-WireGuard。电脑开启系统代理或 TUN。")
                }
                Section("4  ·  检查连接") {
                    Text("最近 3 分钟内握手的每份配置计为一台。断开后最多 3 分钟更新。")
                    Text("用客户端打开 http://harbor.test/，显示 Harbor VPN connected 即已连通。若失败，检查网络隔离、UDP 端口和本地网络权限。")
                }
            }.navigationTitle("接入指南").navigationBarTitleDisplayMode(.inline)
                .toolbar { Button("完成") { dismiss() } }
        }
    }
}
