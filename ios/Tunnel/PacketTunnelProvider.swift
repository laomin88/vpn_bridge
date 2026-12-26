import Darwin
import Foundation
import NetworkExtension

// Bridge Apple's public packetFlow API to the same packet-oriented file
// interface that Harbor uses for Android. No access to private utun handles.
final class PacketTunnelProvider: NEPacketTunnelProvider {
    private let queue = DispatchQueue(label: "app.harbor.packets")
    private var source: DispatchSourceRead?
    private var watchdog: DispatchSourceTimer?
    private var generation = 0
    private enum Failure: Error { case profile, socket, setup, timeout, cancelled }

    override func startTunnel(options: [String: NSObject]?, completionHandler: @escaping (Error?) -> Void) {
        queue.async {
            guard let text = Profile.load(), let profile = Profile.inspect(text),
                  let host = profile.endpoint.split(separator: ":").first else {
                completionHandler(Failure.profile)
                return
            }
            let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: String(host))
            let ipv4 = NEIPv4Settings(addresses: [profile.address], subnetMasks: ["255.255.255.255"])
            ipv4.includedRoutes = [.default()]
            ipv4.excludedRoutes = [NEIPv4Route(destinationAddress: String(host), subnetMask: "255.255.255.255")]
            settings.ipv4Settings = ipv4
            settings.mtu = NSNumber(value: profile.mtu)
            let dns = NEDNSSettings(servers: [profile.dns])
            dns.matchDomains = [""]
            settings.dnsSettings = dns
            let id = self.generation
            self.setTunnelNetworkSettings(settings) { error in
                self.queue.async {
                    guard self.generation == id else { completionHandler(Failure.cancelled); return }
                    if let error { completionHandler(error); return }
                    do {
                        let provider = self.protocolConfiguration as? NETunnelProviderProtocol
                        let rules = provider?.providerConfiguration?["proxyRules"] as? String
                        if rules == RuleStorage.marker && !RuleStorage.issue.isEmpty { throw Failure.setup }
                        try self.startPackets(text, rules: rules, id: id)
                        completionHandler(nil)
                    } catch {
                        self.shutdown()
                        completionHandler(error)
                    }
                }
            }
        }
    }

    private func startPackets(_ text: String, rules: String?, id: Int) throws {
        var pair = [Int32](repeating: -1, count: 2)
        guard socketpair(AF_UNIX, SOCK_DGRAM, 0, &pair) == 0 else { throw Failure.socket }
        defer { Darwin.close(pair[1]) }
        let fd = pair[0]
        guard fcntl(fd, F_SETFL, O_NONBLOCK) == 0,
              !core(rules == nil ? "prepare" : "prepareRules", rules ?? "", text, Int(pair[1])).isEmpty,
              core("activate", "", text).isEmpty else {
            Darwin.close(fd)
            throw Failure.setup
        }
        let reader = DispatchSource.makeReadSource(fileDescriptor: fd, queue: queue)
        reader.setEventHandler { [weak self] in
            guard let self, self.generation == id else { return }
            var batch = [Data]()
            var buffer = [UInt8](repeating: 0, count: 2048)
            for _ in 0..<32 {
                let count = Darwin.recv(fd, &buffer, 2048, 0)
                if count <= 0 { break }
                batch.append(Data(buffer.prefix(count)))
            }
            if !batch.isEmpty {
                _ = self.packetFlow.writePackets(batch, withProtocols: Array(repeating: NSNumber(value: AF_INET), count: batch.count))
            }
        }
        reader.setCancelHandler { Darwin.close(fd) }
        source = reader
        reader.resume()
        readFromSystem(fd, id: id)
        let timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now() + 20, repeating: 5)
        timer.setEventHandler { [weak self] in
            guard let self, self.generation == id,
                  let state = try? JSONSerialization.jsonObject(with: Data(core("clientStatus").utf8)) as? [String: Any],
                  let last = (state["handshake"] as? [Double])?.first else { return }
            if last == 0 || Date().timeIntervalSince1970 - last > 210 {
                self.shutdown()
                self.cancelTunnelWithError(Failure.timeout)
            }
        }
        watchdog = timer
        timer.resume()
    }

    private func readFromSystem(_ fd: Int32, id: Int) {
        packetFlow.readPackets { [weak self] packets, families in
            guard let self else { return }
            self.queue.async {
                guard self.generation == id else { return }
                for (packet, family) in zip(packets, families) where family.int32Value == AF_INET {
                    _ = packet.withUnsafeBytes { Darwin.send(fd, $0.baseAddress, $0.count, 0) }
                }
                self.readFromSystem(fd, id: id)
            }
        }
    }

    override func handleAppMessage(_ messageData: Data, completionHandler: ((Data?) -> Void)?) {
        completionHandler?(messageData == Data("status".utf8) ? Data(core("clientStatus").utf8) : nil)
    }

    private func shutdown() {
        generation += 1
        watchdog?.cancel()
        watchdog = nil
        source?.cancel()
        source = nil
        _ = core("disconnect")
    }

    override func stopTunnel(with reason: NEProviderStopReason, completionHandler: @escaping () -> Void) {
        queue.async {
            self.shutdown()
            completionHandler()
        }
    }
}
