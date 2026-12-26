package app.harbor.vpn;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.widget.Toast;

public final class GatewayService extends Service {
    static final String STOP = "app.harbor.vpn.STOP";
    static String active;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable monitor =
            new Runnable() {
                public void run() {
                    if (active == null) return;
                    if (Engine.networks().stream().noneMatch(n -> n.prefix.equals(active))) {
                        fail("网络地址已改变，服务已停止。请重新导出配置。");
                        return;
                    }
                    handler.postDelayed(this, 5000);
                }
            };

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        if (intent == null || STOP.equals(intent.getAction())) {
            shutdown();
            return START_NOT_STICKY;
        }
        if (active != null) return START_NOT_STICKY;
        String network = intent.getStringExtra("network");
        int port = Engine.prefs(this).getInt("port", 51820);
        NotificationManager manager = getSystemService(NotificationManager.class);
        manager.createNotificationChannel(
                new NotificationChannel("service", "VPN 服务", NotificationManager.IMPORTANCE_LOW));
        PendingIntent open =
                PendingIntent.getActivity(
                        this,
                        1,
                        new Intent(this, MainActivity.class)
                                .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
                        PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop =
                PendingIntent.getService(
                        this,
                        2,
                        new Intent(this, GatewayService.class).setAction(STOP),
                        PendingIntent.FLAG_IMMUTABLE);
        startForeground(
                10,
                new Notification.Builder(this, "service")
                        .setContentTitle("Harbor 服务运行中")
                        .setContentText("WireGuard  ·  UDP " + port)
                        .setSmallIcon(R.drawable.boat)
                        .setOngoing(true)
                        .setContentIntent(open)
                        .addAction(new Notification.Action.Builder(null, "停止服务", stop).build())
                        .build());
        try {
            String err = Engine.call("start", network, Engine.secret(this, false), port, 0);
            if (!err.isEmpty()) {
                fail(err);
            } else {
                active = network;
                handler.postDelayed(monitor, 5000);
            }
        } catch (Exception e) {
            fail("无法读取本机密钥，请解锁设备或重置密钥。");
        }
        return START_NOT_STICKY;
    }

    private void fail(String message) {
        Toast.makeText(this, message, Toast.LENGTH_LONG).show();
        shutdown();
    }

    private void shutdown() {
        handler.removeCallbacks(monitor);
        Engine.call("stop", "", "", 0, 0);
        active = null;
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
    }

    @Override
    public void onDestroy() {
        handler.removeCallbacks(monitor);
        Engine.call("stop", "", "", 0, 0);
        active = null;
        super.onDestroy();
    }
}
