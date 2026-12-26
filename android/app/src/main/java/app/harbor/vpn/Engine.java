package app.harbor.vpn;

import static java.nio.charset.StandardCharsets.US_ASCII;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import java.net.Inet4Address;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.SocketException;
import java.security.KeyStore;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

final class Engine {
  static {
    System.loadLibrary("harbor");
  }

  private static final String ALIAS = "harbor-v1";

  static native String call(String op, String network, String key, int port, int peer);

  static boolean useRules(Context context) {
    return prefs(context).getBoolean("useProxyRules", false);
  }

  static String rules(String op, String arg, String value) {
    String input =
        Base64.encodeToString(
            value.getBytes(java.nio.charset.StandardCharsets.UTF_8), Base64.NO_WRAP);
    String output = call("utf8:" + op, arg, input, 0, 0);
    return new String(
        Base64.decode(output, Base64.NO_WRAP), java.nio.charset.StandardCharsets.UTF_8);
  }

  static String openRules(Context context) {
    String legacy = prefs(context).getString("proxyRuleText", "");
    String issue =
        rules(
            "rulesOpen",
            new java.io.File(context.getNoBackupFilesDir(), "rules").getAbsolutePath(),
            legacy);
    if (issue.isEmpty() && !legacy.isEmpty()) prefs(context).edit().remove("proxyRuleText").apply();
    return issue;
  }

  static class Network {
    final String name;
    final String ip;
    final String prefix;

    Network(String name, InterfaceAddress address) {
      this.name = name;
      ip = address.getAddress().getHostAddress();
      prefix = ip + "/" + address.getNetworkPrefixLength();
    }

    String label() {
      if (name.startsWith("wlan") || name.startsWith("wifi")) return "Wi-Fi";
      if (name.startsWith("eth")) return "以太网";
      return "个人热点";
    }
  }

  static List<Network> networks() {
    List<Network> results = new ArrayList<>();
    try {
      for (NetworkInterface device : Collections.list(NetworkInterface.getNetworkInterfaces())) {
        String name = device.getName();
        if (!name.matches("(wlan|wifi|swlan|eth|ap|softap|bridge|br|sap|rndis|wlp).*")) continue;
        for (InterfaceAddress addr : device.getInterfaceAddresses()) {
          if (addr.getAddress() instanceof Inet4Address && addr.getAddress().isSiteLocalAddress()) {
            results.add(new Network(name, addr));
          }
        }
      }
    } catch (SocketException | SecurityException ignored) {
      // A network switch can invalidate the interface while enumerating it.
    }
    results.sort(
        Comparator.comparing((Network n) -> n.name.startsWith("eth")).thenComparing(n -> n.name));
    return results;
  }

  static SharedPreferences prefs(Context context) {
    return context.getSharedPreferences("harbor", Context.MODE_PRIVATE);
  }

  static synchronized String secret(Context context, boolean reset) throws Exception {
    return stored(context, false, reset ? "" : null);
  }

  static synchronized String changeDevice(Context context, String action, int id, String label)
      throws Exception {
    String name =
        Base64.encodeToString(
            label.getBytes(java.nio.charset.StandardCharsets.UTF_8), Base64.NO_WRAP);
    String changed = call(action, name, secret(context, false), 0, id);
    if (!changed.startsWith("harbor-v2.")) return changed.isEmpty() ? "设备配置无效" : changed;
    stored(context, false, changed);
    String result = call("syncDevices", "", changed, 0, 0);
    if (!result.isEmpty())
      context.stopService(new android.content.Intent(context, GatewayService.class));
    return result;
  }

  // Null reads and a non-empty string replaces the client profile.
  static synchronized String client(Context context, String profile) throws Exception {
    return stored(context, true, profile);
  }

  private static String stored(Context context, boolean client, String replacement)
      throws Exception {
    SharedPreferences prefs = prefs(context);
    String sealedName = client ? "clientSealed" : "sealed";
    String ivName = client ? "clientIv" : "iv";
    String alias = client ? "harbor-client-v1" : ALIAS;
    KeyStore store = KeyStore.getInstance("AndroidKeyStore");
    store.load(null);
    SecretKey key = (SecretKey) store.getKey(alias, null);
    Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
    String secret;
    if (client && "".equals(replacement)) {
      store.deleteEntry(alias);
      if (!prefs.edit().remove(sealedName).remove(ivName).commit())
        throw new IllegalStateException();
      return "";
    }
    if (prefs.contains(sealedName) && replacement == null) {
      if (key == null) throw new IllegalStateException("Keystore unavailable");
      byte[] iv = Base64.decode(prefs.getString(ivName, ""), Base64.NO_WRAP);
      cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(128, iv));
      String previous =
          new String(
              cipher.doFinal(Base64.decode(prefs.getString(sealedName, ""), Base64.NO_WRAP)),
              US_ASCII);
      if (client) return previous;
      secret = call("upgrade", "", previous, 0, 0);
      if (secret.isEmpty()) throw new IllegalStateException("Invalid credentials");
      if (secret.equals(previous)) return previous;
    } else if (client || (replacement != null && !replacement.isEmpty())) {
      if (replacement == null) return "";
      secret = replacement;
    } else {
      secret = call("generate", "", "", 0, 0);
    }

    if (key == null) {
      KeyGenerator gen =
          KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore");
      gen.init(
          new KeyGenParameterSpec.Builder(
                  alias, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
              .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
              .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
              .setKeySize(256)
              .build());
      key = gen.generateKey();
    }
    cipher.init(Cipher.ENCRYPT_MODE, key);
    byte[] sealed = cipher.doFinal(secret.getBytes(US_ASCII));
    if (!prefs
        .edit()
        .putString(sealedName, Base64.encodeToString(sealed, Base64.NO_WRAP))
        .putString(ivName, Base64.encodeToString(cipher.getIV(), Base64.NO_WRAP))
        .commit()) {
      throw new IllegalStateException("Storage unavailable");
    }
    return secret;
  }
}
