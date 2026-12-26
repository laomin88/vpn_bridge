package app.harbor.vpn;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.net.VpnService;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.widget.Toast;
import org.json.JSONObject;

public final class ClientService extends VpnService {
  static final String STOP = "app.harbor.vpn.DISCONNECT";
  static boolean active;
  private final Handler handler = new Handler(Looper.getMainLooper());
  private final Runnable check =
      new Runnable() {
        public void run() {
          if (!active) return;
          try {
            JSONObject stats = new JSONObject(Engine.call("clientStatus", "", "", 0, 0));
            long last = stats.getJSONArray("handshake").getLong(0);
            if ((last == 0 && stats.getLong("uptime") >= 20)
                || (last > 0 && System.currentTimeMillis() / 1000 - last > 210)) {
              fail("无法联系服务端，已断开 VPN。请检查 Wi-Fi、热点或服务地址。");
              return;
            }
          } catch (Exception e) {
            fail("无法获取隧道状态，已断开 VPN。");
            return;
          }
          handler.postDelayed(this, 2000);
        }
      };

  @Override
  public int onStartCommand(Intent intent, int flags, int id) {
    if (intent == null || STOP.equals(intent.getAction())) {
      close();
      return START_NOT_STICKY;
    }
    if (active) return START_NOT_STICKY;
    try {
      if (prepare(this) != null || GatewayService.active != null) throw new IllegalStateException();
      String text = Engine.client(this, null);
      JSONObject profile = new JSONObject(Engine.call("inspect", "", text, 0, 0));
      getSystemService(NotificationManager.class)
          .createNotificationChannel(
              new NotificationChannel("client", "VPN 连接", NotificationManager.IMPORTANCE_LOW));
      PendingIntent open =
          PendingIntent.getActivity(
              this,
              3,
              new Intent(this, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
              PendingIntent.FLAG_IMMUTABLE);
      PendingIntent stop =
          PendingIntent.getService(
              this,
              4,
              new Intent(this, ClientService.class).setAction(STOP),
              PendingIntent.FLAG_IMMUTABLE);
      startForeground(
          11,
          new Notification.Builder(this, "client")
              .setContentTitle("Harbor · 客户端")
              .setContentText(profile.getString("endpoint"))
              .setSmallIcon(R.drawable.boat)
              .setOngoing(true)
              .setContentIntent(open)
              .addAction(new Notification.Action.Builder(null, "断开连接", stop).build())
              .build());
      String rules = Engine.useRules(this) ? "@harbor-current-v1" : null;
      if (rules != null) {
        String issue = Engine.openRules(this);
        if (!issue.isEmpty()) {
          fail(issue);
          return START_NOT_STICKY;
        }
      }
      Builder builder =
          new Builder()
              .setSession("Harbor")
              .setConfigureIntent(open)
              .setMtu(profile.getInt("mtu"))
              .addAddress(profile.getString("address"), 32)
              .addRoute("0.0.0.0", 0)
              .addDnsServer(profile.getString("dns"));
      // Keep DIRECT sockets owned by this client outside its own VPN.
      // Other apps still use the TUN, and the peer socket is protected below.
      if (rules != null) builder.addDisallowedApplication(getPackageName());
      try (ParcelFileDescriptor tun = builder.establish()) {
        if (tun == null) throw new IllegalStateException();
        // Go takes its own descriptor and opens an unconfigured socket.
        int udp =
            Integer.parseInt(
                Engine.call(
                    rules == null ? "prepare" : "prepareRules",
                    rules == null ? "" : rules,
                    text,
                    tun.getFd(),
                    0));
        if (udp < 0 || !protect(udp)) throw new IllegalStateException();
        if (!Engine.call("activate", "", text, 0, 0).isEmpty()) throw new IllegalStateException();
      }
      active = true;
      handler.post(check);
    } catch (Exception e) {
      fail("无法启动 VPN，请检查授权和配置。");
    }
    return START_NOT_STICKY;
  }

  private void fail(String reason) {
    Toast.makeText(this, reason, Toast.LENGTH_LONG).show();
    close();
  }

  private void close() {
    handler.removeCallbacks(check);
    Engine.call("disconnect", "", "", 0, 0);
    active = false;
    stopForeground(STOP_FOREGROUND_REMOVE);
    stopSelf();
  }

  @Override
  public void onDestroy() {
    handler.removeCallbacks(check);
    Engine.call("disconnect", "", "", 0, 0);
    active = false;
    super.onDestroy();
  }

  @Override
  public void onRevoke() {
    handler.post(this::close);
  }
}
