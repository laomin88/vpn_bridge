package app.harbor.vpn;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.net.Uri;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.util.Base64;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.*;
import androidx.core.content.FileProvider;
import androidx.core.view.ViewCompat;
import androidx.core.view.WindowCompat;
import androidx.core.view.WindowInsetsCompat;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Locale;
import java.util.UUID;
import org.json.JSONArray;
import org.json.JSONObject;

public class MainActivity extends Activity {
  private static final int INK = 0xff112947,
      BLUE = 0xff165fe2,
      MUTED = 0xff65778e,
      GREEN = 0xff009478;
  private static final int WHITE = Color.WHITE, BG = 0xfff3f7fc, LIGHT = 0xffebf3ff;
  private static final int FILL = ViewGroup.LayoutParams.MATCH_PARENT,
      WRAP = ViewGroup.LayoutParams.WRAP_CONTENT;
  private static final int RULE_OPEN = 61,
      RULE_SAVE = 62,
      SAVE = 21,
      NOTIFICATIONS = 22,
      OPEN = 23,
      VPN = 24,
      SCAN = 25,
      CAMERA = 26;
  private final Handler handler = new Handler(Looper.getMainLooper());
  // The core keeps these peer indices stable across upgrades.
  private static final int MAC = 0, WINDOWS = 1, ANDROID = 2, IOS = 3;
  private static final String[] PLATFORMS = {"macOS", "Windows", "Android", "iOS"};
  private static final String[] CLIENTS = {"Clash Verge", "Mihomo", "Clash Meta", "WireGuard"};
  private static final int[] ICONS = {
    R.drawable.mac, R.drawable.windows, R.drawable.phone, R.drawable.iphone
  };
  private final TextView[] counts = new TextView[2];
  private LinearLayout clients;
  private final android.util.SparseArray<TextView> peers = new android.util.SparseArray<>();
  private final android.util.SparseArray<View> dots = new android.util.SparseArray<>();
  private final android.util.SparseArray<String> labelsById = new android.util.SparseArray<>();
  private TextView timer, status, power, address, detail, deviceCount;
  private View stateDot;
  private Engine.Network current;
  private int port, pendingPeer;
  private boolean running, clientMode, nativeFile;
  private LinearLayout serverPage, clientPage;
  private TextView serverTab, clientTab, remote, tunnel, remove;
  private ImageView settingsIcon;
  private JSONObject saved;
  private AlertDialog qrDialog;
  private final Runnable poll =
      new Runnable() {
        public void run() {
          update();
          handler.postDelayed(this, 1000);
        }
      };

  @Override
  protected void onCreate(Bundle state) {
    super.onCreate(state);
    if (Engine.openRules(this).isEmpty()) RuleUpdateJob.schedule(this);
    WindowCompat.setDecorFitsSystemWindows(getWindow(), false);
    port = Engine.prefs(this).getInt("port", 51820);
    if (state != null) {
      pendingPeer = state.getInt("pending");
      nativeFile = state.getBoolean("native");
    }
    clientMode =
        ClientService.active
            || (GatewayService.active == null
                && Engine.prefs(this).getBoolean("clientMode", false));
    cleanExports(false);
    ScrollView scroll = new ScrollView(this);
    scroll.setVerticalScrollBarEnabled(false);
    scroll.setBackgroundColor(BG);
    FrameLayout stack = new FrameLayout(this);
    scroll.addView(stack, new ScrollView.LayoutParams(FILL, WRAP));
    ImageView image = new ImageView(this);
    image.setScaleType(ImageView.ScaleType.FIT_XY);
    image.setImageResource(R.drawable.coast);
    stack.addView(image, new FrameLayout.LayoutParams(FILL, dp(370)));
    LinearLayout page = column();
    stack.addView(page, new FrameLayout.LayoutParams(FILL, WRAP));
    int width = getResources().getConfiguration().screenWidthDp;
    int height = Math.min(258, Math.max(245, (int) (width * .65)));
    page.setPadding(dp(18), dp(32), dp(18), dp(32));
    LinearLayout hero = column();
    hero.setPadding(dp(6), 0, dp(6), 0);
    page.addView(hero, box(FILL, height));
    LinearLayout top = row();
    top.addView(icon(R.drawable.boat, BLUE, 28));
    TextView logo = text("Harbor", 25, INK, true);
    logo.setLetterSpacing(-.035f);
    top.addView(logo, margins(weighted(), 8, 0, 0, 0));
    LinearLayout toggle = row();
    toggle.setPadding(dp(3), dp(3), dp(3), dp(3));
    toggle.setBackground(shape(0xafffffff, 19));
    serverTab = text("服务端", 13, INK, true);
    clientTab = text("客户端", 13, INK, true);
    for (TextView tab : new TextView[] {serverTab, clientTab}) {
      tab.setGravity(Gravity.CENTER);
      toggle.addView(tab, box(width < 360 ? 54 : 62, 32));
    }
    top.addView(toggle, margins(box(WRAP, 38), 0, 0, 8, 0));
    ImageView settings = settingsIcon = icon(R.drawable.settings, INK, 22);
    settings.setPadding(dp(9), dp(9), dp(9), dp(9));
    settings.setContentDescription("服务设置");
    clickable(settings, 0x9fffffff, 20, v -> settings());
    top.addView(settings, box(40, 40));
    hero.addView(top, box(FILL, 58));
    hero.addView(new View(this), new LinearLayout.LayoutParams(FILL, 0, 1));
    LinearLayout stateRow = row();
    stateDot = new View(this);
    stateRow.addView(stateDot, margins(box(8, 8), 2, 0, 8, 0));
    status = text("服务未启动", 15, INK, false);
    stateRow.addView(status);
    hero.addView(stateRow);
    timer = text("00:00:00", 42, INK, true);
    timer.setLetterSpacing(-.035f);
    timer.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
    timer.setFontFeatureSettings("tnum");
    hero.addView(timer, margins(box(WRAP, WRAP), 0, 3, 0, 17));
    power = text("启动服务", 17, WHITE, true);
    power.setGravity(Gravity.CENTER);
    power.setSingleLine(true);
    power.setPadding(dp(12), 0, dp(12), 0);
    withIcon(power, R.drawable.power, 19, WHITE, 8);
    power.setElevation(dp(4));
    hero.addView(power, margins(box(153, 50), 0, 0, 0, 38));
    clickable(power, BLUE, 25, v -> toggle());
    LinearLayout traffic = panel(true);
    traffic.addView(metric(0, "已接收", R.drawable.down, BLUE), weighted());
    View rule = new View(this);
    rule.setBackgroundColor(0xffe4eaf2);
    traffic.addView(rule, margins(box(1, 38), 0, 0, 17, 0));
    traffic.addView(metric(1, "已发送", R.drawable.up, GREEN), weighted());
    page.addView(traffic, box(FILL, 70));

    serverPage = column();
    page.addView(serverPage, box(FILL, WRAP));
    LinearLayout serverHeading = section("服务地址", false);
    deviceCount = text("", 13, MUTED, true);
    deviceCount.setFontFeatureSettings("tnum");
    deviceCount.setPadding(dp(11), dp(4), dp(11), dp(4));
    deviceCount.setTooltipText("按最近 3 分钟内握手的客户端配置计数");
    serverHeading.addView(deviceCount);
    serverPage.addView(serverHeading);
    LinearLayout server = panel(true);
    server.addView(tile(R.drawable.wifi, BLUE, LIGHT));
    LinearLayout labels = column();
    address = text("", 17, INK, true);
    address.setSingleLine(true);
    address.setAutoSizeTextTypeUniformWithConfiguration(
        12, 17, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
    labels.addView(address, box(FILL, 24));
    detail = text("", 13, MUTED, false);
    labels.addView(detail, margins(box(WRAP, WRAP), 0, 3, 0, 0));
    server.addView(labels, margins(weighted(), 13, 0, 6, 0));
    server.addView(icon(R.drawable.next, 0xff94a5b8, 18));
    clickable(server, WHITE, 22, v -> settings());
    serverPage.addView(server, box(FILL, 66));

    LinearLayout heading = section("客户端配置", true);
    TextView add = text("＋ 添加设备", 14, BLUE, true);
    add.setGravity(Gravity.CENTER);
    clickable(add, Color.TRANSPARENT, 12, v -> choosePlatform());
    heading.addView(add, 1, box(98, 44));
    serverPage.addView(heading);
    clients = panel(false);
    clients.setPadding(dp(14), 0, dp(6), 0);
    reloadDevices();
    serverPage.addView(clients, box(FILL, WRAP));
    TextView hint = text("客户端需连接同一 Wi-Fi 或本机热点", 13, MUTED, false);
    withIcon(hint, R.drawable.info, 15, MUTED, 6);
    LinearLayout.LayoutParams foot = margins(box(WRAP, WRAP), 0, 13, 0, 14);
    foot.gravity = Gravity.CENTER_HORIZONTAL;
    serverPage.addView(hint, foot);
    clientPage = column();
    page.addView(clientPage, box(FILL, WRAP));
    buildClient();
    selectMode(clientMode);
    ViewCompat.setOnApplyWindowInsetsListener(
        scroll,
        (v, insets) -> {
          androidx.core.graphics.Insets bars =
              insets.getInsets(
                  WindowInsetsCompat.Type.systemBars() | WindowInsetsCompat.Type.displayCutout());
          page.setPadding(dp(18), bars.top, dp(18), bars.bottom);
          image.getLayoutParams().height = bars.top + dp(height + 65);
          image.requestLayout();
          return insets;
        });
    setContentView(scroll);
  }

  private LinearLayout section(String title, boolean guide) {
    LinearLayout line = row();
    line.setPadding(dp(5), 0, dp(5), 0);
    line.setLayoutParams(box(FILL, 45));
    line.addView(text(title, 18, INK, true), weighted());
    if (guide) {
      TextView help = text("接入指南", 14, BLUE, false);
      withIcon(help, R.drawable.help, 16, BLUE, 5);
      help.setGravity(Gravity.CENTER_VERTICAL);
      clickable(help, Color.TRANSPARENT, 12, v -> guide());
      line.addView(help, box(WRAP, 44));
    }
    return line;
  }

  private LinearLayout metric(int index, String title, int res, int color) {
    LinearLayout line = row();
    ImageView arrow = icon(res, color, 18);
    arrow.setBackground(shape(index == 0 ? LIGHT : 0xffe3f8f4, 18));
    arrow.setPadding(dp(9), dp(9), dp(9), dp(9));
    line.addView(arrow, box(36, 36));
    LinearLayout labels = column();
    labels.addView(text(title, 13, MUTED, false));
    counts[index] = text("0 B", 20, INK, true);
    counts[index].setSingleLine(true);
    counts[index].setAutoSizeTextTypeUniformWithConfiguration(
        12, 20, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
    labels.addView(counts[index], margins(box(FILL, 25), 0, 3, 0, 0));
    line.addView(labels, margins(weighted(), 11, 0, 2, 0));
    return line;
  }

  private static int kind(int i) {
    return i % PLATFORMS.length;
  }

  private static String platformTitle(int i) {
    return PLATFORMS[kind(i)] + (i < PLATFORMS.length ? "" : " " + (i / PLATFORMS.length + 1));
  }

  private String deviceName(int i) {
    String name = labelsById.get(i, "");
    return name.isEmpty() ? platformTitle(i) : name;
  }

  private void reloadDevices() {
    clients.removeAllViews();
    peers.clear();
    dots.clear();
    labelsById.clear();
    try {
      String list = Engine.call("devices", "", Engine.secret(this, false), 0, 0);
      JSONArray data =
          new JSONArray(new String(Base64.decode(list, Base64.NO_WRAP), StandardCharsets.UTF_8));
      for (int pos = 0; pos < data.length(); pos++) {
        JSONObject d = data.getJSONObject(pos);
        labelsById.put(d.getInt("id"), d.getString("name"));
      }
      for (int k = 0; k < PLATFORMS.length; k++) {
        for (int j = 0; j < labelsById.size(); j++) {
          int i = labelsById.keyAt(j);
          if (kind(i) != k) continue;
          if (clients.getChildCount() > 0) {
            View separator = new View(this);
            separator.setBackgroundColor(0xffe8eef5);
            clients.addView(separator, margins(box(FILL, 1), 56, 0, 0, 0));
          }
          clients.addView(client(i), box(FILL, 62));
        }
      }
      if (data.length() == 0)
        clients.addView(text("暂无设备，请点上方添加设备", 14, MUTED, false), box(FILL, 54));
    } catch (Exception e) {
      TextView retry = text("无法读取设备，解锁后点此重试", 14, BLUE, false);
      clickable(retry, Color.TRANSPARENT, 12, v -> reloadDevices());
      clients.addView(retry, box(FILL, 54));
    }
  }

  private void choosePlatform() {
    new AlertDialog.Builder(this)
        .setTitle("添加设备 · 选择平台")
        .setItems(PLATFORMS, (d, k) -> nameDevice(k, true))
        .setNegativeButton("取消", null)
        .show();
  }

  private void nameDevice(int id, boolean create) {
    EditText input = new EditText(this);
    input.setSingleLine(true);
    input.setHint("设备名称（可选）");
    input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
    if (!create) input.setText(labelsById.get(id, ""));
    LinearLayout content = column();
    content.setPadding(dp(22), dp(8), dp(22), 0);
    content.addView(input, box(FILL, 50));
    content.addView(text(create ? "新设备将获得独立的密钥和隧道地址。" : "重命名后，原有配置仍可用。", 13, MUTED, false));
    AlertDialog dialog =
        new AlertDialog.Builder(this)
            .setTitle((create ? "添加" : "重命名") + " · " + platformTitle(id))
            .setView(content)
            .setNegativeButton("取消", null)
            .setPositiveButton(create ? "添加" : "保存", null)
            .show();
    dialog
        .getButton(AlertDialog.BUTTON_POSITIVE)
        .setOnClickListener(
            v -> {
              if (changeDevice(create ? "add" : "rename", id, input.getText().toString()))
                dialog.dismiss();
            });
  }

  private void manageDevice(int id) {
    String title = deviceName(id) + " · 10.66.0." + (id + 2);
    new AlertDialog.Builder(this)
        .setTitle(title)
        .setItems(
            new String[] {"重命名", "更换密钥", "移除设备"},
            (d, index) -> {
              if (index == 0) {
                nameDevice(id, false);
                return;
              }
              boolean rotate = index == 1;
              String action = rotate ? "更换密钥" : "移除设备";
              new AlertDialog.Builder(this)
                  .setTitle(action + " · " + deviceName(id))
                  .setMessage((rotate ? "旧配置将立即失效，需要重新导出。" : "该设备将立即断开，旧配置永久失效。") + "其他设备不受影响。")
                  .setNegativeButton("取消", null)
                  .setPositiveButton(
                      action, (confirm, ok) -> changeDevice(rotate ? "rotate" : "revoke", id, ""))
                  .show();
            })
        .setNegativeButton("取消", null)
        .show();
  }

  private boolean changeDevice(String action, int id, String name) {
    try {
      String result = Engine.changeDevice(this, action, id, name);
      reloadDevices();
      update();
      if (!result.isEmpty()) {
        message(result);
        return false;
      }
      if (action.equals("revoke") || action.equals("rotate")) cleanExports(true);
      return true;
    } catch (Exception e) {
      message("无法保存设备，请解锁后重试。");
      return false;
    }
  }

  private LinearLayout client(int i) {
    LinearLayout line = row();
    line.addView(
        tile(
            ICONS[kind(i)],
            kind(i) == WINDOWS ? BLUE : kind(i) == ANDROID ? GREEN : INK,
            kind(i) == WINDOWS ? LIGHT : kind(i) == ANDROID ? 0xffe3f8f4 : 0xffedf1f6));
    LinearLayout labels = column();
    TextView name = text(deviceName(i), 16, INK, true);
    name.setSingleLine(true);
    name.setEllipsize(android.text.TextUtils.TruncateAt.END);
    labels.addView(name, box(FILL, 22));
    LinearLayout sub = row();
    dots.put(i, new View(this));
    sub.addView(dots.get(i), margins(box(6, 6), 0, 0, 5, 0));
    peers.put(i, text(CLIENTS[kind(i)], 13, MUTED, false));
    peers.get(i).setMaxLines(1);
    peers.get(i).setEllipsize(android.text.TextUtils.TruncateAt.END);
    peers
        .get(i)
        .setAutoSizeTextTypeUniformWithConfiguration(
            10, 13, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
    sub.addView(peers.get(i), weighted());
    labels.addView(sub, margins(box(FILL, 18), 0, 4, 3, 0));
    line.addView(labels, margins(weighted(), 13, 0, 0, 0));
    TextView export = text("导出", 14, BLUE, true);
    withIcon(export, kind(i) != WINDOWS ? R.drawable.qrcode : R.drawable.export, 16, BLUE, 5);
    export.setBackground(shape(LIGHT, 18));
    export.setPadding(dp(8), 0, dp(8), 0);
    export.setMaxLines(1);
    export.setAutoSizeTextTypeUniformWithConfiguration(
        11, 14, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
    export.setGravity(Gravity.CENTER);
    line.addView(export, box(76, 36));
    clickable(export, LIGHT, 18, v -> export(i));
    TextView more = text("•••", 14, MUTED, true);
    more.setGravity(Gravity.CENTER);
    more.setContentDescription("管理 " + deviceName(i));
    clickable(more, Color.TRANSPARENT, 14, v -> manageDevice(i));
    line.addView(more, box(42, 44));
    clickable(line, Color.TRANSPARENT, 14, v -> export(i));
    return line;
  }

  @Override
  protected void onSaveInstanceState(Bundle out) {
    out.putInt("pending", pendingPeer);
    out.putBoolean("native", nativeFile);
    super.onSaveInstanceState(out);
  }

  @Override
  protected void onResume() {
    super.onResume();
    poll.run();
  }

  @Override
  protected void onPause() {
    handler.removeCallbacks(poll);
    if (qrDialog != null) qrDialog.dismiss();
    super.onPause();
  }

  private TextView useRules, useGlobal, policyHint, ruleEditor;

  private void buildPolicy() {
    clientPage.addView(section("代理策略", false));
    LinearLayout card = panel(false);
    LinearLayout choices = row();
    choices.setBackground(shape(LIGHT, 14));
    choices.setPadding(dp(3), dp(3), dp(3), dp(3));
    useRules = text("规则代理", 14, BLUE, true);
    useGlobal = text("全局代理", 14, BLUE, true);
    for (TextView v : new TextView[] {useRules, useGlobal}) {
      v.setGravity(Gravity.CENTER);
      choices.addView(v, new LinearLayout.LayoutParams(0, dp(40), 1));
    }
    card.addView(choices, margins(box(FILL, WRAP), 0, 14, 0, 0));
    LinearLayout actions = row();
    policyHint = text("", 13, MUTED, false);
    actions.addView(policyHint, weighted());
    ruleEditor = text("规则与订阅", 14, BLUE, true);
    ruleEditor.setGravity(Gravity.END | Gravity.CENTER_VERTICAL);
    clickable(ruleEditor, Color.TRANSPARENT, 10, v -> editRules());
    actions.addView(ruleEditor, box(84, 48));
    card.addView(actions, box(FILL, 52));
    clientPage.addView(card, box(FILL, WRAP));
    renderPolicy();
  }

  private void renderPolicy() {
    boolean rules = Engine.useRules(this);
    for (TextView tab : new TextView[] {useRules, useGlobal}) {
      boolean selected = rules == (tab == useRules);
      tab.setSelected(selected);
      tab.setTextColor(selected ? WHITE : INK);
      clickable(
          tab,
          selected ? BLUE : Color.TRANSPARENT,
          12,
          v -> {
            if (ClientService.active || running) {
              message("断开 VPN 后可切换代理策略。");
              return;
            }
            Engine.prefs(this).edit().putBoolean("useProxyRules", tab == useRules).apply();
            renderPolicy();
          });
    }
    policyHint.setText(rules ? "按顺序匹配，首条生效" : "接管的 IPv4 流量走隧道");
  }

  private RuleEditor editor;

  private void editRules() {
    String issue = Engine.openRules(this);
    if (!issue.isEmpty()) {
      message(issue);
      return;
    }
    try {
      editor = new RuleEditor(new JSONObject(Engine.rules("rulesState", "", "")));
      editor.show();
    } catch (Exception e) {
      message("无法加载规则");
    }
  }

  private final class RuleEditor {
    final boolean locked = ClientService.active || running;
    final LinearLayout local = column(), feeds = column(), body = column();
    final TextView error = text("", 14, BLUE, true), stat = text("", 13, MUTED, false);
    final EditText draft = new EditText(MainActivity.this),
        address = new EditText(MainActivity.this),
        sample = new EditText(MainActivity.this);
    final Switch auto = new Switch(MainActivity.this);
    final String[] kinds = {"rules", "domain", "ipcidr", "classical"},
        actions = {"Harbor", "DIRECT", "REJECT"};
    final int[] times = {3600, 21600, 86400, 604800};
    final Spinner
        kind = choices("Mihomo 配置", "域名集合 · domain", "IP 网段 · ipcidr", "规则集合 · classical"),
        action = choices("命中时代理", "命中时直连", "命中时拒绝"),
        interval = choices("1 小时", "6 小时", "每天", "每周");
    final TextView rulesTab = text("规则", 15, BLUE, true), feedTab = text("订阅与更新", 15, BLUE, true);
    final TextView refresh = text("立即更新", 14, BLUE, true);
    final TextView sourceLabel = text("", 14, INK, true);
    final LinearLayout commands = row();
    final EditText subscribed = new EditText(MainActivity.this);
    final JSONObject initial;
    AlertDialog dialog;
    boolean busy;
    String exported;

    RuleEditor(JSONObject state) {
      initial = state;
    }

    Spinner choices(String... labels) {
      Spinner s = new Spinner(MainActivity.this);
      ArrayAdapter<String> adapter =
          new ArrayAdapter<>(MainActivity.this, android.R.layout.simple_spinner_item, labels);
      adapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
      s.setAdapter(adapter);
      s.setEnabled(!locked);
      return s;
    }

    TextView option(String label, View.OnClickListener listener) {
      TextView v = text(label, 14, BLUE, true);
      v.setGravity(Gravity.CENTER);
      clickable(v, LIGHT, 10, listener);
      return v;
    }

    void field(EditText v, String hint) {
      v.setHint(hint);
      v.setTextColor(INK);
      v.setHintTextColor(MUTED);
      v.setTextSize(14);
      v.setSingleLine(true);
      v.setInputType(
          InputType.TYPE_CLASS_TEXT
              | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
              | InputType.TYPE_TEXT_VARIATION_URI);
      v.setBackground(shape(BG, 10));
      v.setPadding(dp(10), 0, dp(10), 0);
      v.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
      v.setSaveEnabled(false);
    }

    void page(boolean remote) {
      local.setVisibility(remote ? View.GONE : View.VISIBLE);
      feeds.setVisibility(remote ? View.VISIBLE : View.GONE);
      if (!remote) {
        String url = address.getText().toString().trim();
        boolean root = !url.isEmpty() && kind.getSelectedItemPosition() == 0;
        sourceLabel.setText(
            root
                ? "订阅规则 · 只读"
                : draft.getText().toString().equals(Engine.call("defaultRules", "", "", 0, 0))
                    ? "内置规则 · Mihomo"
                    : "Mihomo YAML  ·  本机规则");
        draft.setVisibility(root ? View.GONE : View.VISIBLE);
        commands.setVisibility(root ? View.GONE : View.VISIBLE);
        subscribed.setVisibility(root ? View.VISIBLE : View.GONE);
        if (root) {
          boolean saved =
              url.equals(initial.optString("url")) && initial.optString("kind").equals("rules");
          subscribed.setText(saved ? Engine.rules("rulesExport", "", "") : "保存并启用后即可查看订阅规则。");
        }
      }
      for (TextView tab : new TextView[] {rulesTab, feedTab}) {
        boolean selected = remote == (tab == feedTab);
        tab.setTextColor(selected ? WHITE : BLUE);
        tab.setBackground(shape(selected ? BLUE : LIGHT, 10));
      }
      error.setText("");
    }

    void status(JSONObject state) {
      StringBuilder s =
          new StringBuilder(state.optInt("count") + " 条主规则 · " + state.optInt("sources") + " 个来源");
      if (state.optBoolean("builtin") && state.optLong("updated") == 0) s.append("\n正在使用随应用提供的列表");
      java.text.DateFormat fmt =
          java.text.DateFormat.getDateTimeInstance(
              java.text.DateFormat.SHORT, java.text.DateFormat.SHORT);
      for (String k : new String[] {"updated", "next"})
        if (state.optLong(k) > 0)
          s.append(k.equals("next") ? "\n下次检查  " : "\n上次更新  ")
              .append(fmt.format(new java.util.Date(state.optLong(k) * 1000L)));
      if (!state.optString("problem").isEmpty())
        s.append("\n" + state.optString("problem") + "，已保留原规则");
      stat.setText(s.toString());
      refresh.setVisibility(state.optInt("sources") > 0 ? View.VISIBLE : View.GONE);
    }

    void show() {
      MainActivity host = MainActivity.this;
      body.setPadding(dp(20), dp(14), dp(20), 0);
      LinearLayout tabs = row();
      for (TextView t : new TextView[] {rulesTab, feedTab}) {
        t.setGravity(Gravity.CENTER);
        t.setOnClickListener(v -> page(v == feedTab));
        tabs.addView(t, new LinearLayout.LayoutParams(0, dp(40), 1));
      }
      body.addView(tabs, box(FILL, 40));
      ScrollView scroll = new ScrollView(host);
      LinearLayout pages = column();
      pages.addView(local);
      pages.addView(feeds);
      scroll.addView(pages);
      body.addView(scroll, new LinearLayout.LayoutParams(FILL, WRAP, 1));
      body.addView(error, margins(box(FILL, WRAP), 0, 8, 0, 0));
      local.addView(sourceLabel, margins(box(FILL, WRAP), 0, 14, 0, 8));
      draft.setText(initial.optString("text"));
      draft.setContentDescription("规则内容");
      draft.setInputType(
          InputType.TYPE_CLASS_TEXT
              | InputType.TYPE_TEXT_FLAG_MULTI_LINE
              | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
      for (EditText view : new EditText[] {draft, subscribed}) {
        view.setGravity(Gravity.TOP | Gravity.START);
        view.setTypeface(Typeface.MONOSPACE);
        view.setTextColor(INK);
        view.setTextSize(12);
        view.setPadding(dp(10), dp(10), dp(10), dp(10));
        view.setBackground(shape(BG, 10));
        view.setSaveEnabled(false);
        view.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        view.setOnTouchListener(
            (v, event) -> {
              v.getParent().requestDisallowInterceptTouchEvent(true);
              return false;
            });
        if (locked || view == subscribed) {
          view.setKeyListener(null);
          view.setTextIsSelectable(true);
        }
        local.addView(view, box(FILL, 178));
      }
      if (!locked) {
        commands.addView(
            option(
                "导入文件",
                v ->
                    startActivityForResult(
                        new Intent(Intent.ACTION_OPEN_DOCUMENT)
                            .addCategory(Intent.CATEGORY_OPENABLE)
                            .setType("*/*"),
                        RULE_OPEN)),
            new LinearLayout.LayoutParams(0, dp(40), 1));
        commands.addView(
            option(
                "使用内置",
                v ->
                    new AlertDialog.Builder(host)
                        .setTitle("使用内置规则？")
                        .setMessage("保存后替换本机规则并移除自定义订阅地址，保留自动更新设置。")
                        .setNegativeButton("取消", null)
                        .setPositiveButton(
                            "恢复",
                            (d, w) -> {
                              draft.setText(Engine.call("defaultRules", "", "", 0, 0));
                              address.setText("");
                              kind.setSelection(0);
                              page(false);
                            })
                        .show()),
            new LinearLayout.LayoutParams(0, dp(40), 1));
        local.addView(commands, margins(box(FILL, WRAP), 0, 8, 0, 4));
      }
      local.addView(
          text("Harbor 代理 · DIRECT 直连 · REJECT 拒绝", 13, BLUE, true),
          margins(box(FILL, WRAP), 0, 7, 0, 5));
      local.addView(text("内置规则拦截广告，国内域名和 IP、局域网直连，其余走 Harbor。支持离线使用和远端更新。", 13, MUTED, false));
      field(sample, "预览域名或 IPv4");
      LinearLayout preview = row();
      preview.addView(sample, new LinearLayout.LayoutParams(0, dp(43), 1));
      preview.addView(option("检查", v -> run("rulesPreview")), margins(box(66, 43), 6, 0, 0, 0));
      local.addView(preview, margins(box(FILL, WRAP), 0, 12, 0, 4));
      if (initial.optBoolean("builtin")) {
        feeds.addView(
            text("内置规则 · MetaCubeX", 15, BLUE, true), margins(box(FILL, WRAP), 0, 14, 0, 6));
        feeds.addView(text("广告域名、国内域名和国内 IP 网段一起更新，无需填写订阅地址。", 13, MUTED, false));
      }
      feeds.addView(stat, margins(box(FILL, WRAP), 0, 12, 0, 9));
      refresh.setGravity(Gravity.CENTER);
      clickable(refresh, LIGHT, 10, v -> run("rulesRefresh"));
      feeds.addView(refresh, box(FILL, 44));
      auto.setText("自动更新");
      auto.setTextColor(INK);
      auto.setChecked(initial.optBoolean("auto"));
      auto.setEnabled(!locked);
      feeds.addView(auto, box(FILL, 46));
      auto.setOnCheckedChangeListener(
          (v, on) -> interval.setVisibility(on ? View.VISIBLE : View.GONE));
      interval.setVisibility(auto.isChecked() ? View.VISIBLE : View.GONE);
      feeds.addView(interval, box(FILL, 44));
      field(address, "https://");
      address.setText(initial.optString("url"));
      address.setEnabled(!locked);
      feeds.addView(text("自定义订阅地址（可选）", 14, INK, true), margins(box(FILL, WRAP), 0, 14, 0, 7));
      feeds.addView(address, box(FILL, 45));
      kind.setSelection(
          Math.max(0, java.util.Arrays.asList(kinds).indexOf(initial.optString("kind"))));
      action.setSelection(
          Math.max(0, java.util.Arrays.asList(actions).indexOf(initial.optString("action"))));
      for (int i = 0; i < times.length; i++)
        if (times[i] == initial.optInt("interval")) interval.setSelection(i);
      feeds.addView(kind, box(FILL, 46));
      feeds.addView(action, box(FILL, 44));
      kind.setOnItemSelectedListener(
          new AdapterView.OnItemSelectedListener() {
            public void onItemSelected(AdapterView<?> parent, View v, int i, long id) {
              action.setVisibility(i == 0 ? View.GONE : View.VISIBLE);
            }

            public void onNothingSelected(AdapterView<?> parent) {}
          });
      feeds.addView(
          text("完整配置会接管规则，清空地址可恢复本机规则。单独的集合优先匹配，支持 YAML、文本及 MRS（域名或网段）。", 13, MUTED, false));
      feeds.addView(text("只添加可信的公网 HTTPS 链接。订阅可改变直连和拒绝策略。更新失败时保留上次规则。", 13, MUTED, false));
      status(initial);
      boolean remote =
          !initial.optString("url").isEmpty() && initial.optString("kind").equals("rules");
      page(remote);
      AlertDialog.Builder builder =
          new AlertDialog.Builder(host)
              .setTitle("代理规则")
              .setView(body)
              .setNegativeButton(locked ? "完成" : "取消", null)
              .setNeutralButton("导出规则", null);
      if (!locked) builder.setPositiveButton("保存并启用", null);
      dialog = builder.show();
      dialog.setOnDismissListener(
          d -> {
            if (editor == this) editor = null;
          });
      dialog
          .getButton(AlertDialog.BUTTON_NEUTRAL)
          .setOnClickListener(
              v ->
                  new AlertDialog.Builder(host)
                      .setTitle("导出当前 Mihomo 规则片段？")
                      .setMessage("使用已保存的规则，需配合 Harbor 代理组。内容可能包含私有订阅链接，请妥善保管。")
                      .setNegativeButton("取消", null)
                      .setPositiveButton(
                          "导出",
                          (d, i) -> {
                            exported = Engine.rules("rulesExport", "", "");
                            startActivityForResult(
                                new Intent(Intent.ACTION_CREATE_DOCUMENT)
                                    .setType("application/yaml")
                                    .putExtra(Intent.EXTRA_TITLE, "Harbor-rules.yaml"),
                                RULE_SAVE);
                          })
                      .show());
      if (!locked)
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> run("rulesSave"));
    }

    void run(String op) {
      if (busy) return;
      boolean save = op.equals("rulesSave"), preview = op.equals("rulesPreview");
      if (save && (running || ClientService.active)) {
        message("请先断开 VPN。");
        return;
      }
      String raw;
      try {
        raw =
            new JSONObject()
                .put("text", draft.getText().toString())
                .put("url", address.getText().toString().trim())
                .put("kind", kinds[kind.getSelectedItemPosition()])
                .put("action", actions[action.getSelectedItemPosition()])
                .put("interval", times[interval.getSelectedItemPosition()])
                .put("auto", auto.isChecked())
                .toString();
      } catch (Exception e) {
        error.setText("请检查规则参数");
        return;
      }
      String host = sample.getText().toString().trim();
      busy = true;
      error.setText("正在校验规则及订阅…");
      dialog.setCancelable(false);
      for (int i = -3; i <= -1; i++) dialog.getButton(i).setEnabled(false);
      new Thread(
              () -> {
                String result = Engine.rules(op, host, raw);
                if (save && result.isEmpty()) {
                  Engine.prefs(getApplicationContext())
                      .edit()
                      .putBoolean("useProxyRules", true)
                      .apply();
                  RuleUpdateJob.schedule(getApplicationContext());
                }
                runOnUiThread(
                    () -> {
                      if (isDestroyed() || editor != this) return;
                      busy = false;
                      dialog.setCancelable(true);
                      for (int i = -3; i <= -1; i++) dialog.getButton(i).setEnabled(true);
                      if (preview) {
                        error.setText(
                            result.isEmpty()
                                ? "规则格式正确"
                                : result.equals("PROXY")
                                    ? "代理"
                                    : result.equals("DIRECT")
                                        ? "直连"
                                        : result.equals("REJECT") ? "拒绝" : result);
                        return;
                      }
                      if (!result.isEmpty()) {
                        error.setText(result + "。原规则已保留。");
                        return;
                      }
                      if (save) {
                        renderPolicy();
                        dialog.dismiss();
                        message("规则已保存并启用");
                      } else {
                        try {
                          status(new JSONObject(Engine.rules("rulesState", "", "")));
                        } catch (Exception ignored) {
                        }
                        error.setText("已更新，新的连接将使用最新规则。");
                      }
                    });
              },
              "Harbor rules")
          .start();
    }

    void file(int request, Uri uri) {
      new Thread(
              () -> {
                try {
                  if (request == RULE_SAVE) {
                    try (OutputStream stream = getContentResolver().openOutputStream(uri, "wt")) {
                      stream.write(exported.getBytes(StandardCharsets.UTF_8));
                    }
                    runOnUiThread(() -> message("已导出规则"));
                  } else {
                    try (java.io.InputStream in = getContentResolver().openInputStream(uri);
                        java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream()) {
                      byte[] buf = new byte[8192];
                      int n;
                      while ((n = in.read(buf)) != -1) {
                        if (out.size() + n > 524288) throw new IOException();
                        out.write(buf, 0, n);
                      }
                      String text =
                          StandardCharsets.UTF_8
                              .newDecoder()
                              .decode(java.nio.ByteBuffer.wrap(out.toByteArray()))
                              .toString();
                      runOnUiThread(
                          () -> {
                            if (editor == this && !locked) draft.setText(text);
                          });
                    }
                  }
                } catch (Exception e) {
                  runOnUiThread(() -> message("文件读写失败，请使用 512 KB 以内的 UTF-8 规则文件。"));
                }
              })
          .start();
    }
  }

  private void buildClient() {
    clientPage.addView(section("连接目标", true));
    LinearLayout target = panel(true);
    target.addView(tile(R.drawable.wifi, BLUE, LIGHT));
    LinearLayout labels = column();
    remote = text("", 16, INK, true);
    remote.setSingleLine(true);
    remote.setAutoSizeTextTypeUniformWithConfiguration(
        11, 16, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
    tunnel = text("", 13, MUTED, false);
    labels.addView(remote, box(FILL, 24));
    labels.addView(tunnel, margins(box(WRAP, WRAP), 0, 4, 0, 0));
    target.addView(labels, margins(weighted(), 12, 0, 0, 0));
    remove = text("移除", 14, BLUE, false);
    remove.setGravity(Gravity.CENTER);
    clickable(remove, Color.TRANSPARENT, 14, v -> forget());
    target.addView(remove, box(48, 48));
    clientPage.addView(target, box(FILL, 78));
    buildPolicy();
    clientPage.addView(section("添加配置", false));
    LinearLayout choices = panel(false);
    for (int j = 0; j < 2; j++) {
      boolean qr = j == 0;
      LinearLayout item = row();
      item.addView(tile(qr ? R.drawable.qrcode : R.drawable.file, BLUE, LIGHT));
      LinearLayout info = column();
      info.addView(text(qr ? "扫一扫" : "导入文件", 16, INK, true));
      info.addView(
          text(qr ? "扫描服务端二维码，确认后连接" : "选择 .conf 文件或二维码图片", 13, MUTED, false),
          margins(box(WRAP, WRAP), 0, 5, 0, 0));
      item.addView(info, margins(weighted(), 12, 0, 0, 0));
      item.addView(icon(R.drawable.next, 0xff94a5b8, 18));
      clickable(
          item,
          Color.TRANSPARENT,
          14,
          v -> {
            if (qr) scan();
            else openFile();
          });
      choices.addView(item, box(FILL, 74));
      if (qr) {
        View divider = new View(this);
        divider.setBackgroundColor(0xffe8eef5);
        choices.addView(divider, margins(box(FILL, 1), 56, 0, 0, 0));
      }
    }
    clientPage.addView(choices, box(FILL, WRAP));
    TextView hint =
        text("两台手机连接同一 Wi-Fi 或服务端热点。\n在另一台 Harbor 的服务端，点 Android 旁的“导出”。", 13, MUTED, false);
    hint.setLineSpacing(dp(4), 1);
    clientPage.addView(hint, margins(box(FILL, WRAP), 6, 14, 5, 12));
  }

  private void selectMode(boolean client) {
    if (client != clientMode
        && (running || GatewayService.active != null || ClientService.active)) {
      message("请先停止服务或断开 VPN 再切换。");
      return;
    }
    clientMode = client;
    Engine.prefs(this).edit().putBoolean("clientMode", client).apply();
    for (TextView tab : new TextView[] {serverTab, clientTab}) {
      boolean chosen = (tab == clientTab) == client;
      clickable(tab, chosen ? BLUE : Color.TRANSPARENT, 16, v -> selectMode(tab == clientTab));
      tab.setTextColor(chosen ? WHITE : INK);
      tab.setSelected(chosen);
    }
    serverPage.setVisibility(client ? View.GONE : View.VISIBLE);
    clientPage.setVisibility(client ? View.VISIBLE : View.GONE);
    settingsIcon.setImageResource(client ? R.drawable.help : R.drawable.settings);
    settingsIcon.setContentDescription(client ? "客户端帮助" : "服务设置");
    settingsIcon.setOnClickListener(
        v -> {
          if (clientMode) guide();
          else settings();
        });
    if (client) {
      try {
        saved = inspect(Engine.client(this, null));
      } catch (Exception e) {
        saved = null;
        message("无法读取配置，请重新导入。");
      }
    }
    withIcon(power, client && saved == null ? R.drawable.qrcode : R.drawable.power, 19, WHITE, 8);
    update();
  }

  private JSONObject inspect(String text) throws Exception {
    if (text == null || text.isEmpty() || text.length() > 4096 || text.indexOf(0) >= 0) return null;
    String result = Engine.call("inspect", "", text, 0, 0);
    return result.isEmpty() ? null : new JSONObject(result);
  }

  private void importClient(String text) {
    if (!clientMode || running || ClientService.active || GatewayService.active != null) return;
    try {
      String content = text != null && text.startsWith("\uFEFF") ? text.substring(1) : text;
      JSONObject next = inspect(content);
      if (next == null) throw new IOException();
      new AlertDialog.Builder(this)
          .setTitle(saved == null ? "连接这台设备？" : "替换现有 VPN 配置？")
          .setMessage(
              "服务端 " + next.getString("endpoint") + "\n连接后，IPv4 流量按所选策略处理，DNS 经此设备解析。请仅导入自己信任的配置。")
          .setNegativeButton("取消", null)
          .setNeutralButton("仅保存", (d, w) -> saveClient(content, next, false))
          .setPositiveButton("保存并连接", (d, w) -> saveClient(content, next, true))
          .show();
    } catch (Exception e) {
      message("未识别到 Harbor 配置，请扫描服务端的 Android 或 iOS 配置码。");
    }
  }

  private void saveClient(String content, JSONObject next, boolean connectNow) {
    if (!clientMode || running || ClientService.active || GatewayService.active != null) return;
    try {
      Engine.client(this, content);
      saved = next;
      update();
    } catch (Exception e) {
      message("无法保存配置，请解锁设备后重试。");
      return;
    }
    if (connectNow) requestVPN();
  }

  private void forget() {
    if (running) return;
    new AlertDialog.Builder(this)
        .setTitle("移除本机的客户端配置？")
        .setNegativeButton("取消", null)
        .setPositiveButton(
            "移除",
            (d, w) -> {
              try {
                Engine.client(this, "");
                saved = null;
                update();
              } catch (Exception e) {
                message("移除失败，请重试。");
              }
            })
        .show();
  }

  private void openFile() {
    if (running) {
      message("请先断开 VPN。");
      return;
    }
    startActivityForResult(
        new Intent(Intent.ACTION_OPEN_DOCUMENT)
            .setType("*/*")
            .addCategory(Intent.CATEGORY_OPENABLE),
        OPEN);
  }

  private void scan() {
    if (running) {
      message("请先断开 VPN。");
      return;
    }
    if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
      requestPermissions(new String[] {Manifest.permission.CAMERA}, CAMERA);
      return;
    }
    startActivityForResult(new Intent(this, ScanActivity.class), SCAN);
  }

  private void toggleClient() {
    if (running || ClientService.active) {
      startService(new Intent(this, ClientService.class).setAction(ClientService.STOP));
      handler.postDelayed(this::update, 150);
      return;
    }
    if (saved == null) {
      scan();
      return;
    }
    requestVPN();
  }

  private void requestVPN() {
    if (!clientMode
        || running
        || saved == null
        || ClientService.active
        || GatewayService.active != null) return;
    try {
      Intent permission = VpnService.prepare(this);
      if (permission == null) connect();
      else startActivityForResult(permission, VPN);
    } catch (RuntimeException e) {
      message("无法获得 VPN 授权，请检查系统设置。");
    }
  }

  private void connect() {
    if (!clientMode || running || saved == null || GatewayService.active != null) return;
    startForegroundService(new Intent(this, ClientService.class));
    handler.postDelayed(this::update, 150);
  }

  private void updateClient() {
    try {
      JSONObject state = new JSONObject(Engine.call("clientStatus", "", "", 0, 0));
      boolean on = state.getBoolean("running");
      boolean connected = on && state.getJSONArray("activePeers").getBoolean(0);
      if (running != on) {
        running = on;
        clickable(power, on ? INK : BLUE, 25, v -> toggle());
      }
      status.setText(connected ? "VPN 已连接" : on ? "等待握手" : saved == null ? "尚未导入配置" : "VPN 未连接");
      ruleEditor.setText("规则与订阅");
      String action = on ? "断开连接" : saved == null ? "扫码连接" : "连接 VPN";
      if (!action.contentEquals(power.getText())) {
        power.setText(action);
        withIcon(power, !on && saved == null ? R.drawable.qrcode : R.drawable.power, 19, WHITE, 8);
      }
      stateDot.setBackground(shape(connected ? GREEN : on ? BLUE : MUTED, 4));
      long t = state.getLong("uptime");
      timer.setText(String.format(Locale.ROOT, "%02d:%02d:%02d", t / 3600, t / 60 % 60, t % 60));
      counts[0].setText(bytes(state.getLong("received")));
      counts[1].setText(bytes(state.getLong("sent")));
      remote.setText(saved == null ? "等待添加服务端" : saved.getString("endpoint"));
      tunnel.setText(saved == null ? "扫描二维码或导入文件" : "WireGuard  ·  " + saved.getString("address"));
      remove.setVisibility(saved != null && !on ? View.VISIBLE : View.GONE);
    } catch (Exception e) {
      status.setText("无法读取连接状态");
    }
  }

  private void update() {
    if (clientMode) {
      updateClient();
      return;
    }
    List<Engine.Network> list = Engine.networks();
    String preferred =
        GatewayService.active != null
            ? GatewayService.active
            : Engine.prefs(this).getString("address", "");
    current =
        list.stream()
            .filter(n -> n.prefix.equals(preferred))
            .findFirst()
            .orElse(GatewayService.active == null && !list.isEmpty() ? list.get(0) : null);
    address.setText(current == null ? "等待网络连接" : current.ip + ":" + port);
    detail.setText(current == null ? "连接 Wi-Fi 或打开个人热点" : current.label() + "  ·  WireGuard / UDP");
    try {
      JSONObject stats = new JSONObject(Engine.call("status", "", "", 0, 0));
      boolean on = stats.getBoolean("running");
      if (running != on) {
        running = on;
        clickable(power, on ? INK : BLUE, 25, v -> toggle());
      }
      power.setText(on ? "停止服务" : "启动服务");
      status.setText(on ? "服务运行中" : "服务未启动");
      stateDot.setBackground(shape(on ? GREEN : MUTED, 4));
      long t = stats.getLong("uptime");
      timer.setText(String.format(Locale.ROOT, "%02d:%02d:%02d", t / 3600, t / 60 % 60, t % 60));
      counts[0].setText(bytes(stats.getLong("received")));
      counts[1].setText(bytes(stats.getLong("sent")));
      showDeviceCount(stats.getInt("connectedDevices"));
      JSONArray active = stats.getJSONArray("activePeers");
      for (int pos = 0; pos < peers.size(); pos++) {
        int i = peers.keyAt(pos);
        boolean recent = active.getBoolean(i);
        String detail = labelsById.get(i, "").isEmpty() ? CLIENTS[kind(i)] : PLATFORMS[kind(i)];
        String description = recent ? "已握手 · 10.66.0." + (i + 2) : detail + " · 未连接";
        if (!description.contentEquals(peers.get(i).getText())) peers.get(i).setText(description);
        peers.get(i).setTextColor(recent ? GREEN : MUTED);
        dots.get(i).setBackground(shape(recent ? GREEN : 0xffb6c4d3, 3));
      }
    } catch (org.json.JSONException e) {
      status.setText("无法读取服务状态");
      showDeviceCount(-1);
    }
  }

  private void showDeviceCount(int count) {
    String label = count < 0 ? "连接数未知" : "已连接 " + count + " 台";
    if (label.contentEquals(deviceCount.getText())) return;
    deviceCount.setText(label);
    deviceCount.setTextColor(count > 0 ? 0xff00725e : MUTED);
    deviceCount.setBackground(shape(count > 0 ? 0xffd9f5ee : 0xffe6edf5, 16));
  }

  private String bytes(long bytes) {
    String[] units = {"B", "KB", "MB", "GB"};
    double value = bytes;
    int unit = 0;
    while (value >= 1024 && unit < 3) {
      value /= 1024;
      unit++;
    }
    return String.format(Locale.ROOT, unit == 0 ? "%.0f %s" : "%.1f %s", value, units[unit]);
  }

  private void toggle() {
    if (clientMode) {
      toggleClient();
      return;
    }
    if (running) {
      stopService(new Intent(this, GatewayService.class));
      handler.postDelayed(this::update, 150);
    } else if (Build.VERSION.SDK_INT >= 33
        && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
            != PackageManager.PERMISSION_GRANTED
        && !Engine.prefs(this).getBoolean("asked", false)) {
      Engine.prefs(this).edit().putBoolean("asked", true).apply();
      requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, NOTIFICATIONS);
    } else start();
  }

  @Override
  public void onRequestPermissionsResult(int code, String[] names, int[] grants) {
    super.onRequestPermissionsResult(code, names, grants);
    if (code == NOTIFICATIONS && !clientMode) start();
    if (code == CAMERA && clientMode) {
      if (grants.length > 0 && grants[0] == PackageManager.PERMISSION_GRANTED) scan();
      else message("扫码需要相机权限，也可在“导入文件”中选择二维码图片。");
    }
  }

  private void start() {
    if (current == null) {
      message("请连接 Wi-Fi 或打开个人热点，等客户端加入后重试。");
      return;
    }
    startForegroundService(
        new Intent(this, GatewayService.class).putExtra("network", current.prefix));
    handler.postDelayed(this::update, 150);
  }

  private void guide() {
    if (clientMode) {
      new AlertDialog.Builder(this)
          .setTitle("连接另一台手机")
          .setMessage(
              "1. 两台手机连接同一 Wi-Fi 或服务端热点。\n\n"
                  + "2. 在另一台 Harbor 的服务端启动服务，点 Android 旁的“导出 → 显示二维码”。\n\n"
                  + "3. 点“扫一扫”，核对服务端地址，点“保存并连接”，允许系统授权。也可导入 .conf 文件或二维码图片。\n\n"
                  + "4. 打开 http://harbor.test/ 验证连接。仅转发 IPv4。")
          .setPositiveButton("知道了", null)
          .show();
      return;
    }
    new AlertDialog.Builder(this)
        .setTitle("接入指南")
        .setMessage(
            "先让客户端加入同一 Wi-Fi 或本机热点。在 Harbor 启动服务，点对应设备旁的“导出”。\n\n"
                + "已连接设备\n"
                + "最近 3 分钟内握手的每份配置计为一台。断开后最多 3 分钟更新。\n\n"
                + "Harbor 内置客户端\n"
                + "同一平台的其他设备请先点“添加设备”，点行尾“•••”管理单台设备。点对应设备旁的“导出 → 显示二维码”。在另一台 Harbor"
                + " 切到客户端，扫码保存并连接 VPN。\n\n"
                + "iOS · WireGuard\n"
                + "点“显示二维码”，在另一台 iPhone 的 WireGuard 中点 + → 扫描二维码。也可导入"
                + " Harbor-iOS.conf。保存后允许添加 VPN，打开隧道开关。仅转发 IPv4。\n\n"
                + "Mac · Clash Verge\n"
                + "选择“导出 Clash Verge 配置”，将 YAML 文件拖入“订阅”页并启用。原版请选 Clash Meta 内核，Rev 使用"
                + " Mihomo。开启系统代理。\n\n"
                + "Windows · Mihomo\n"
                + "导入 Windows 文件并启用，打开系统代理。\n\n"
                + "Android · Clash Meta\n"
                + "在另一台 Android 设备上打开“配置” → + → 文件 → 浏览文件。点 Configuration.yaml 旁的 ⋮ →"
                + " 导入，选择 Harbor-Android.yaml。返回保存并选中配置，启动后允许 VPN。\n\n"
                + "使用 Clash 时选规则模式，在 Harbor 组确认选中 Harbor-WireGuard。所有客户端均可访问"
                + " http://harbor.test/ 验证连接。")
        .setPositiveButton("知道了", null)
        .show();
  }

  private void settings() {
    List<Engine.Network> options = Engine.networks();
    LinearLayout form = column();
    form.setPadding(dp(22), dp(12), dp(22), 0);
    RadioGroup networks = new RadioGroup(this);
    for (int i = 0; i < options.size(); i++) {
      Engine.Network n = options.get(i);
      RadioButton radio = new RadioButton(this);
      radio.setId(i + 1);
      radio.setText(n.label() + "   " + n.ip + "   (" + n.name + ")");
      radio.setEnabled(!running);
      networks.addView(radio);
      if (current != null && current.prefix.equals(n.prefix)) networks.check(i + 1);
    }
    if (options.isEmpty()) form.addView(text("请连接 Wi-Fi 或打开个人热点", 14, MUTED, false));
    form.addView(networks);
    form.addView(text("UDP 端口", 14, MUTED, false), margins(box(WRAP, WRAP), 0, 12, 0, 2));
    EditText input = new EditText(this);
    input.setInputType(InputType.TYPE_CLASS_NUMBER);
    input.setText(String.valueOf(port));
    input.setEnabled(!running);
    form.addView(input);
    form.addView(
        text(running ? "请先停止服务再修改设置。" : "范围为 1024–65535。地址或端口改变后，请重新导出配置。", 14, MUTED, false));
    AlertDialog dialog =
        new AlertDialog.Builder(this)
            .setTitle("服务设置")
            .setView(form)
            .setNegativeButton("取消", null)
            .setPositiveButton("完成", null)
            .setNeutralButton("重置密钥", (d, w) -> confirmReset())
            .create();
    dialog.show();
    dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setEnabled(!running);
    dialog
        .getButton(AlertDialog.BUTTON_POSITIVE)
        .setOnClickListener(
            v -> {
              if (!running) {
                int value;
                try {
                  value = Integer.parseInt(input.getText().toString());
                } catch (NumberFormatException e) {
                  value = 0;
                }
                if (value < 1024 || value > 65535) {
                  input.setError("请输入 1024–65535");
                  return;
                }
                port = value;
                int index = networks.getCheckedRadioButtonId() - 1;
                String address = index < 0 ? "" : options.get(index).prefix;
                Engine.prefs(this)
                    .edit()
                    .putInt("port", port)
                    .putString("address", address)
                    .apply();
                update();
              }
              dialog.dismiss();
            });
  }

  private void confirmReset() {
    new AlertDialog.Builder(this)
        .setTitle("重置全部密钥？")
        .setMessage("将清空已有设备并重建四份默认配置。全部旧配置立即失效。")
        .setNegativeButton("取消", null)
        .setPositiveButton(
            "重置",
            (d, w) -> {
              if (GatewayService.active != null) return;
              try {
                Engine.secret(this, true);
                reloadDevices();
                cleanExports(true);
                message("已重置全部密钥");
              } catch (Exception e) {
                message("无法重置密钥，请解锁设备后重试。");
              }
            })
        .show();
  }

  private String filename(int i) {
    return "Harbor-"
        + platformTitle(i).replace(" ", "-")
        + (kind(i) == IOS || (kind(i) != WINDOWS && nativeFile) ? ".conf" : ".yaml");
  }

  private void export(int i) {
    if (current == null) {
      message("请先连接 Wi-Fi 或打开个人热点。");
      return;
    }
    nativeFile = kind(i) != WINDOWS;
    if (kind(i) != WINDOWS) {
      String[] options =
          kind(i) != IOS
              ? new String[] {
                "显示二维码", "导出 Harbor 配置 (.conf)", "导出 " + CLIENTS[kind(i)] + " 配置 (.yaml)"
              }
              : new String[] {"显示二维码", "导出配置 (.conf)"};
      new AlertDialog.Builder(this)
          .setTitle(deviceName(i) + " · Harbor / " + CLIENTS[kind(i)])
          .setItems(
              options,
              (d, w) -> {
                if (w == 0) showQR(i);
                else {
                  nativeFile = w == 1;
                  exportFile(i);
                }
              })
          .setNegativeButton("取消", null)
          .show();
      return;
    }
    exportFile(i);
  }

  private void showQR(int i) {
    try {
      if (current == null) throw new IOException();
      String encoded = Engine.call("qr", current.prefix, Engine.secret(this, false), port, i);
      byte[] png = Base64.decode(encoded, Base64.NO_WRAP);
      Bitmap bitmap = BitmapFactory.decodeByteArray(png, 0, png.length);
      if (bitmap == null) throw new IOException();

      LinearLayout body = column();
      body.setGravity(Gravity.CENTER_HORIZONTAL);
      body.setPadding(dp(18), dp(16), dp(18), dp(4));
      TextView steps =
          text(
              kind(i) == MAC
                  ? "在 Mac 的 Harbor 中点“扫码连接”\n将此码对准 Mac 摄像头"
                  : "在另一台 Harbor 切到“客户端”\n点“扫一扫”，核对地址后保存并连接",
              15,
              INK,
              false);
      steps.setGravity(Gravity.CENTER);
      body.addView(steps);
      ImageView code = new ImageView(this);
      code.setImageBitmap(bitmap);
      code.setContentDescription("WireGuard 配置二维码");
      code.setAdjustViewBounds(true);
      code.setMaxWidth(dp(310));
      body.addView(code, margins(box(WRAP, WRAP), 0, 10, 0, 8));
      body.addView(text("二维码含私钥，请勿转发或公开展示", 13, MUTED, false));
      ScrollView scroll = new ScrollView(this);
      scroll.addView(body);
      qrDialog =
          new AlertDialog.Builder(this)
              .setTitle(platformTitle(i) + " · Harbor / WireGuard")
              .setView(scroll)
              .setPositiveButton("完成", null)
              .create();
      qrDialog.getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
      qrDialog.setOnDismissListener(
          d -> {
            code.setImageDrawable(null);
            qrDialog = null;
          });
      qrDialog.show();
    } catch (Exception e) {
      message("无法生成二维码，请检查网络或导出文件。");
    }
  }

  private void exportFile(int i) {
    new AlertDialog.Builder(this)
        .setTitle("导出 " + filename(i))
        .setMessage(
            "用于 "
                + platformTitle(i)
                + " 的 "
                + (nativeFile ? "Harbor / WireGuard" : CLIENTS[kind(i)])
                + "。文件含私钥，仅发送到自己的设备，每份配置限一台设备使用。")
        .setNegativeButton("取消", null)
        .setNeutralButton(
            "保存文件",
            (d, w) -> {
              pendingPeer = i;
              Intent save =
                  new Intent(Intent.ACTION_CREATE_DOCUMENT)
                      .addCategory(Intent.CATEGORY_OPENABLE)
                      .setType("application/octet-stream")
                      .putExtra(Intent.EXTRA_TITLE, filename(i));
              startActivityForResult(save, SAVE);
            })
        .setPositiveButton("分享文件", (d, w) -> share(i))
        .show();
  }

  private byte[] profile(int i) throws Exception {
    if (current == null) throw new IOException();
    String content =
        Engine.call(
            nativeFile ? "conf" : "profile", current.prefix, Engine.secret(this, false), port, i);
    if (!content.startsWith(nativeFile ? "[Interface]" : "# Harbor")) throw new IOException();
    return content.getBytes(StandardCharsets.UTF_8);
  }

  @Override
  protected void onActivityResult(int request, int result, Intent data) {
    super.onActivityResult(request, result, data);
    if (request == RULE_OPEN || request == RULE_SAVE) {
      if (editor != null && result == RESULT_OK && data != null && data.getData() != null)
        editor.file(request, data.getData());
      return;
    }
    if (request == VPN) {
      if (result == RESULT_OK) connect();
      else message("连接已取消，配置已保留。");
      return;
    }
    if (result == RESULT_OK && data != null && request == SCAN) {
      importClient(data.getStringExtra("profile"));
      return;
    }
    if (result == RESULT_OK && data != null && request == OPEN) {
      Uri uri = data.getData();
      new Thread(
              () -> {
                String content = ScanActivity.readProfile(getContentResolver(), uri);
                handler.post(
                    () -> {
                      if (isDestroyed() || isFinishing() || !clientMode) return;
                      if (content == null) message("无法识别，请选择清晰的配置二维码图片或 .conf 文件。");
                      else importClient(content);
                    });
              },
              "harbor-import")
          .start();
      return;
    }
    if (request != SAVE || result != RESULT_OK || data == null) return;
    try (OutputStream out = getContentResolver().openOutputStream(data.getData())) {
      update();
      out.write(profile(pendingPeer));
      message("配置已保存");
    } catch (Exception e) {
      message("无法保存配置，请检查网络和存储权限。");
    }
  }

  private void share(int i) {
    try {
      File dir = new File(getCacheDir(), "exports/" + UUID.randomUUID());
      if (!dir.mkdirs()) throw new IOException();
      File file = new File(dir, filename(i));
      try (FileOutputStream out = new FileOutputStream(file)) {
        out.write(profile(i));
      }
      Uri uri = FileProvider.getUriForFile(this, getPackageName() + ".files", file);
      Intent intent =
          new Intent(Intent.ACTION_SEND)
              .setType("application/octet-stream")
              .putExtra(Intent.EXTRA_STREAM, uri)
              .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
      intent.setClipData(ClipData.newRawUri(filename(i), uri));
      startActivity(Intent.createChooser(intent, "分享配置"));
      handler.postDelayed(
          () -> {
            file.delete();
            dir.delete();
          },
          600000);
    } catch (Exception e) {
      message("无法分享配置，请尝试保存文件。");
    }
  }

  private void cleanExports(boolean all) {
    File[] dirs = new File(getCacheDir(), "exports").listFiles();
    if (dirs == null) return;
    for (File dir : dirs) {
      if (!all && System.currentTimeMillis() - dir.lastModified() < 600000) continue;
      File[] files = dir.listFiles();
      if (files != null) for (File file : files) file.delete();
      dir.delete();
    }
  }

  private void message(String msg) {
    Toast.makeText(this, msg, Toast.LENGTH_LONG).show();
  }

  private int dp(int value) {
    return Math.round(value * getResources().getDisplayMetrics().density);
  }

  private LinearLayout.LayoutParams box(int w, int h) {
    return new LinearLayout.LayoutParams(w > 0 ? dp(w) : w, h > 0 ? dp(h) : h);
  }

  private LinearLayout.LayoutParams weighted() {
    return new LinearLayout.LayoutParams(0, WRAP, 1);
  }

  private LinearLayout.LayoutParams margins(
      LinearLayout.LayoutParams p, int l, int t, int r, int b) {
    p.setMargins(dp(l), dp(t), dp(r), dp(b));
    return p;
  }

  private LinearLayout column() {
    LinearLayout view = new LinearLayout(this);
    view.setOrientation(LinearLayout.VERTICAL);
    return view;
  }

  private LinearLayout row() {
    LinearLayout view = new LinearLayout(this);
    view.setGravity(Gravity.CENTER_VERTICAL);
    return view;
  }

  private LinearLayout panel(boolean horizontal) {
    LinearLayout view = horizontal ? row() : column();
    view.setBackground(shape(WHITE, 22));
    view.setPadding(dp(18), 0, dp(18), 0);
    view.setElevation(dp(2));
    view.setOutlineSpotShadowColor(0x4024538d);
    view.setOutlineAmbientShadowColor(0x4024538d);
    return view;
  }

  private GradientDrawable shape(int color, int radius) {
    GradientDrawable drawable = new GradientDrawable();
    drawable.setColor(color);
    drawable.setCornerRadius(dp(radius));
    return drawable;
  }

  private void clickable(View v, int color, int radius, View.OnClickListener action) {
    v.setBackground(
        new RippleDrawable(
            ColorStateList.valueOf(0x221c67ea), shape(color, radius), shape(WHITE, radius)));
    v.setOnClickListener(action);
  }

  private TextView text(String s, int size, int color, boolean bold) {
    TextView view = new TextView(this);
    view.setText(s);
    view.setTextSize(size);
    view.setTextColor(color);
    view.setIncludeFontPadding(false);
    if (bold) view.setTypeface(Typeface.DEFAULT_BOLD);
    return view;
  }

  private ImageView icon(int id, int color, int size) {
    ImageView view = new ImageView(this);
    view.setImageResource(id);
    view.setColorFilter(color);
    view.setLayoutParams(box(size, size));
    return view;
  }

  private ImageView tile(int id, int color, int bg) {
    ImageView view = icon(id, color, 43);
    view.setPadding(dp(10), dp(10), dp(10), dp(10));
    view.setBackground(shape(bg, 14));
    return view;
  }

  private void withIcon(TextView v, int id, int size, int color, int gap) {
    Drawable icon = getDrawable(id).mutate();
    icon.setTint(color);
    icon.setBounds(0, 0, dp(size), dp(size));
    v.setCompoundDrawables(icon, null, null, null);
    v.setCompoundDrawablePadding(dp(gap));
  }
}
