import SwiftUI

struct DeviceCountBadge: View {
    let count: Int

    var body: some View {
        let tint = count > 0 ? Color(red: 0, green: 0.44, blue: 0.36)
                             : Color(red: 0.33, green: 0.41, blue: 0.51)
        Text("已连接 \(count) 台")
            .font(.system(size: 13, weight: .semibold).monospacedDigit())
            .foregroundStyle(tint)
            .padding(.horizontal, 11).padding(.vertical, 4)
            .background(tint.opacity(0.09), in: Capsule())
            .accessibilityLabel("已连接 \(count) 台设备")
            .help("按最近 3 分钟内握手的客户端配置计数")
    }
}
