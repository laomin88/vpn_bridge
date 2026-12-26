import SwiftUI

import UniformTypeIdentifiers

enum ProxyPolicy {
    static let enabledKey = "useProxyRules"
    static let defaults = core("defaultRules")
    static var current: String? {
        UserDefaults.standard.bool(forKey: enabledKey) ? RuleStorage.marker : nil
    }
    static func validate(_ text: String) -> String {
        if !RuleStorage.issue.isEmpty { return RuleStorage.issue }
        return core("validateRules", "", text)
    }
}

struct ProxyPolicyPicker: View {
    let locked: Bool
    @AppStorage(ProxyPolicy.enabledKey) private var enabled = false
    @State private var editing = false

    var body: some View {
        Group {
            #if os(macOS)
            HStack(spacing: 12) {
                Text("代理策略").font(.system(size: 16, weight: .semibold))
                Spacer()
                settings
                picker.frame(width: 208)
            }.frame(height: 32).padding(.bottom, 6)
            #else
            VStack(alignment: .leading, spacing: 10) {
                picker
                HStack {
                    Text(locked ? "断开后可切换" : enabled ? "按顺序匹配，首条生效" : "接管的 IPv4 流量走隧道")
                        .font(.footnote).foregroundStyle(.secondary)
                    Spacer()
                    settings
                }
            }.padding(.vertical, 14)
            #endif
        }
        .sheet(isPresented: $editing) {
            ProxyRuleEditor(locked: locked) { enabled = true }
        }
    }
    private var settings: some View {
        Button("规则与订阅") { editing = true }
            .buttonStyle(.plain).foregroundStyle(Color.ocean)
    }
    private var picker: some View {
        Picker("代理策略", selection: $enabled) {
            Text("规则代理").tag(true)
            Text("全局代理").tag(false)
        }
        .pickerStyle(.segmented).labelsHidden().disabled(locked)
        .help("断开后可切换。全局代理仅作用于 Harbor 接管的流量。")
    }
}

private struct RuleForm: Codable, Equatable {
    var text = ProxyPolicy.defaults
    var url = ""
    var kind = "rules"
    var action = "Harbor"
    var interval = 86400
    var auto = true
    var updated = 0
    var next = 0
    var count = 0
    var sources = 0
    var problem = ""
    var builtin = false

    var json: String { (try? String(decoding: JSONEncoder().encode(self), as: UTF8.self)) ?? "" }
    var remote: Bool { !url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && kind == "rules" }
    static func load() -> Self {
        guard RuleStorage.issue.isEmpty,
              let value = try? JSONDecoder().decode(Self.self, from: Data(core("rulesState").utf8))
        else { return Self() }
        return value
    }
}
private struct RuleFile: FileDocument {
    static var readableContentTypes: [UTType] { [.yaml, .plainText] }
    let data: Data
    init(_ text: String) { data = Data(text.utf8) }
    init(configuration: ReadConfiguration) throws { data = configuration.file.regularFileContents ?? Data() }
    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper { FileWrapper(regularFileWithContents: data) }
}

private struct ProxyRuleEditor: View {
    @Environment(\.dismiss) private var dismiss
    @State private var form: RuleForm
    @State private var saved: RuleForm
    @State private var page = 0
    @State private var sample = ""
    @State private var output = ""
    @State private var message = ""
    @State private var busy = false
    @State private var importing = false
    @State private var exporting = false
    @State private var confirmExport = false
    @State private var confirmReset = false
    @State private var file = RuleFile("")
    let locked: Bool
    let save: () -> Void

    init(locked: Bool, subscription: Bool = false, save: @escaping () -> Void) {
        let initial = RuleForm.load()
        _form = State(initialValue: initial)
        _saved = State(initialValue: initial)
        _page = State(initialValue: subscription || initial.remote ? 1 : 0)
        self.locked = locked
        self.save = save
    }
    private var readonly: Bool { locked || busy }
    private var subscriptionText: String {
        saved.remote && saved.url == form.url ? core("rulesExport") : "保存并启用后即可查看订阅规则。"
    }
    private func run(_ refresh: Bool) {
        let raw = form.json
        busy = true
        message = ""
        Task {
            let issue = await Task.detached {
                refresh ? core("rulesRefresh") : core("rulesSave", "", raw)
            }.value
            busy = false
            guard issue.isEmpty else { message = issue + "。原规则已保留。"; return }
            saved = RuleForm.load()
            form = saved
            if refresh { message = "已更新，新的连接将使用最新规则。" }
            else { save(); dismiss() }
        }
    }
    private func loadFile(_ url: URL) {
        let access = url.startAccessingSecurityScopedResource()
        defer { if access { url.stopAccessingSecurityScopedResource() } }
        guard let size = try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize, size <= 524288,
              let text = try? String(contentsOf: url, encoding: .utf8), !text.utf8.contains(0)
        else { message = "请选择 512 KB 以内的 UTF-8 规则文件。"; return }
        form.text = text
        message = ""
    }
    private func date(_ n: Int) -> String {
        Date(timeIntervalSince1970: Double(n)).formatted(date: .abbreviated, time: .shortened)
    }
    @ViewBuilder private var rules: some View {
        HStack {
            Text(form.remote ? "订阅规则 · 只读" : form.text == ProxyPolicy.defaults ? "内置规则 · Mihomo" : "Mihomo YAML").fontWeight(.semibold)
            Spacer()
            if !locked && !form.remote {
                Button("导入文件") { importing = true }
                Button("使用内置") { confirmReset = true }.disabled(form.text == ProxyPolicy.defaults && form.url.isEmpty)
            }
        }.disabled(busy)
        TextEditor(text: form.remote ? .constant(subscriptionText) : $form.text)
            .font(.system(size: 13, design: .monospaced))
            .autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            #endif
            .disabled(readonly || form.remote)
            .scrollContentBackground(.hidden)
            .padding(10).frame(height: 208)
            .background(Color.ocean.opacity(0.055), in: RoundedRectangle(cornerRadius: 12))
            .accessibilityLabel("规则内容")
        Text("Harbor 代理  ·  DIRECT 直连  ·  REJECT 拒绝")
            .foregroundStyle(Color.ocean).fontWeight(.medium)
        Text(!form.remote && form.text == ProxyPolicy.defaults
             ? "拦截广告，国内域名和 IP、局域网直连，其余走 Harbor。内置列表可离线使用，在“订阅与更新”中检查更新。"
             : "按顺序匹配。支持 RULE-SET 和 rule-providers。只保留分流规则，已声明的节点和策略组统一走 Harbor。")
            .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        HStack {
            TextField("预览域名或 IPv4", text: $sample)
                .textFieldStyle(.roundedBorder).autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            Button("检查") {
                let value = sample, raw = form.json
                busy = true
                Task {
                    let answer = await Task.detached { core("rulesPreview", value, raw) }.value
                    busy = false
                    output = ["DIRECT":"直连", "PROXY":"代理", "REJECT":"拒绝", "":"规则格式正确"][answer] ?? answer
                }
            }.disabled(busy)
        }
        if !output.isEmpty { Text(output).foregroundStyle(Color.ocean) }
    }
    @ViewBuilder private var subscription: some View {
        if saved.builtin {
            Label("内置规则 · MetaCubeX", systemImage: "checkmark.seal.fill")
                .fontWeight(.semibold).foregroundStyle(Color.ocean)
            Text("广告域名、国内域名和国内 IP 网段会一起更新，无需填写订阅地址。")
                .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
        if saved.sources > 0 {
            HStack {
                VStack(alignment: .leading, spacing: 5) {
                    if saved.updated > 0 {
                        Text("上次更新  \(date(saved.updated))")
                    } else { Text("正在使用随应用提供的列表") }
                    if saved.next > 0 { Text("下次检查  \(date(saved.next))").foregroundStyle(.secondary) }
                }.font(.footnote)
                Spacer()
                Button("立即更新") { run(true) }.disabled(busy || form != saved)
            }
            if !saved.problem.isEmpty { Text(saved.problem + "。已保留上次规则。").foregroundStyle(.orange) }
        }
        Toggle("自动更新", isOn: $form.auto).toggleStyle(.switch).disabled(readonly)
        if form.auto {
            Picker("默认间隔", selection: $form.interval) {
                Text("1 小时").tag(3600)
                Text("6 小时").tag(21600)
                Text("每天").tag(86400)
                Text("每周").tag(604800)
            }.pickerStyle(.segmented).disabled(readonly)
        }
        Divider()
        HStack {
            Text("自定义订阅地址（可选）").fontWeight(.semibold)
            Spacer()
            if !form.url.isEmpty && !locked {
                Button("移除订阅", role: .destructive) { form.url = ""; form.kind = "rules" }
            }
        }.disabled(readonly)
        TextField("https://", text: $form.url).textFieldStyle(.roundedBorder)
            .autocorrectionDisabled().disabled(readonly)
            #if os(iOS)
            .keyboardType(.URL).textInputAutocapitalization(.never)
            #endif
        Picker("内容类型", selection: $form.kind) {
            Text("配置").tag("rules")
            Text("域名").tag("domain")
            Text("IP 网段").tag("ipcidr")
            Text("混合").tag("classical")
        }.pickerStyle(.segmented).disabled(readonly)
        if form.kind != "rules" {
            Picker("命中时", selection: $form.action) {
                Text("代理").tag("Harbor")
                Text("直连").tag("DIRECT")
                Text("拒绝").tag("REJECT")
            }.pickerStyle(.segmented).disabled(readonly)
        }
        Text(form.kind == "rules" ? "留空沿用本机规则。填写后使用远程 rules，清空地址可恢复已保存的本机规则。" : "优先匹配 \(form.kind) 集合，未命中时继续匹配本机规则。支持 YAML、文本和 MRS（域名或网段）。")
            .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        Text("只添加可信的公网 HTTPS 链接。订阅可改变直连和拒绝策略。更新失败时继续用上次的规则。")
            .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text("代理规则").font(.title2.bold())
                Spacer()
                Text("\(saved.count) 条主规则 · \(saved.sources) 个来源").font(.footnote).foregroundStyle(.secondary)
            }
            Picker("管理", selection: $page) {
                Text("规则").tag(0)
                Text("订阅与更新").tag(1)
            }.pickerStyle(.segmented).labelsHidden()
            ScrollView {
                VStack(alignment: .leading, spacing: 13) {
                    if page == 0 { rules } else { subscription }
                }.font(.system(size: 14)).padding(2)
            }
            if busy { HStack { ProgressView().controlSize(.small); Text("正在校验规则及订阅…") } }
            else if !RuleStorage.issue.isEmpty { Text(RuleStorage.issue).foregroundStyle(.red) }
            else if !message.isEmpty { Text(message).foregroundStyle(.secondary).font(.callout) }
            else if locked { Text("已连接，可刷新现有订阅。断开后可编辑。").foregroundStyle(.secondary).font(.footnote) }
            HStack {
                Button(locked ? "完成" : "取消") { dismiss() }.keyboardShortcut(.cancelAction)
                Spacer()
                Button("导出规则") { confirmExport = true }.disabled(form != saved)
                if !locked {
                    Button("保存并启用") { run(false) }.buttonStyle(.borderedProminent)
                        .disabled(!RuleStorage.issue.isEmpty)
                }
            }.controlSize(.large).disabled(busy)
        }.padding(20)
        #if os(macOS)
        .frame(width: 580, height: 612)
        #endif
        .tint(.ocean).interactiveDismissDisabled(busy)
        .onChange(of: form) { _ in output = ""; if form != saved { message = "" } }
        .onChange(of: sample) { _ in output = "" }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.data]) { result in
            if case .success(let url) = result { loadFile(url) }
        }
        .fileExporter(isPresented: $exporting, document: file, contentType: .yaml, defaultFilename: "Harbor-rules.yaml") { _ in }
        .alert("导出 Mihomo 规则片段？", isPresented: $confirmExport) {
            Button("导出") { file = RuleFile(core("rulesExport")); exporting = true }
            Button("取消", role: .cancel) {}
        } message: { Text("只导出已保存的规则，需配合名为 Harbor 的代理组。内容可能包含私有订阅链接，请妥善保管。") }
        .alert("使用内置规则？", isPresented: $confirmReset) {
            Button("使用内置") { form.text = ProxyPolicy.defaults; form.url = ""; form.kind = "rules" }
            Button("取消", role: .cancel) {}
        } message: { Text("保存后替换本机规则并移除自定义订阅地址，保留自动更新设置。") }
    }
}
