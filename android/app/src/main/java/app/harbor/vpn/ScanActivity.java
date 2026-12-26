package app.harbor.vpn;

import android.app.Activity;
import android.content.ContentResolver;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.ImageDecoder;
import android.net.Uri;
import android.os.Bundle;
import android.view.Gravity;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.Toast;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.BinaryBitmap;
import com.google.zxing.RGBLuminanceSource;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;
import com.journeyapps.barcodescanner.CameraPreview;
import com.journeyapps.barcodescanner.DecoratedBarcodeView;
import com.journeyapps.barcodescanner.DefaultDecoderFactory;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Collections;

public final class ScanActivity extends Activity {
    private DecoratedBarcodeView scanner;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        scanner = new DecoratedBarcodeView(this);
        scanner.setStatusText("将 Harbor 服务端的配置二维码放入框内");
        scanner.setDecoderFactory(
                new DefaultDecoderFactory(Collections.singleton(BarcodeFormat.QR_CODE)));
        scanner.decodeSingle(
                result -> {
                    setResult(RESULT_OK, new Intent().putExtra("profile", result.getText()));
                    finish();
                });
        scanner.getBarcodeView()
                .addStateListener(
                        new CameraPreview.StateListener() {
                            public void previewSized() {}

                            public void previewStarted() {}

                            public void previewStopped() {}

                            public void cameraClosed() {}

                            public void cameraError(Exception error) {
                                if (!isFinishing()) {
                                    Toast.makeText(
                                                    ScanActivity.this,
                                                    "无法打开相机，请改用“导入文件”。",
                                                    Toast.LENGTH_LONG)
                                            .show();
                                    finish();
                                }
                            }
                        });
        Button cancel = new Button(this);
        cancel.setText("取消");
        cancel.setOnClickListener(v -> finish());
        FrameLayout.LayoutParams params =
                new FrameLayout.LayoutParams(
                        FrameLayout.LayoutParams.WRAP_CONTENT,
                        FrameLayout.LayoutParams.WRAP_CONTENT,
                        Gravity.TOP | Gravity.START);
        params.leftMargin = Math.round(14 * getResources().getDisplayMetrics().density);
        params.topMargin = Math.round(52 * getResources().getDisplayMetrics().density);
        scanner.addView(cancel, params);
        setContentView(scanner);
    }

    // Read only the user-selected document. Both image and camera scans return
    // plain text for the same Harbor parser and user confirmation.
    static String readProfile(ContentResolver resolver, Uri uri) {
        try {
            String type = resolver.getType(uri);
            if (type == null || !type.startsWith("image/")) {
                try (InputStream in = resolver.openInputStream(uri)) {
                    ByteArrayOutputStream data = new ByteArrayOutputStream();
                    byte[] block = new byte[1024];
                    int n;
                    while ((n = in.read(block)) != -1) {
                        data.write(block, 0, n);
                        if (data.size() > 4096) break;
                    }
                    if (data.size() <= 4096) {
                        String text = new String(data.toByteArray(), StandardCharsets.UTF_8);
                        if (text.contains("[Interface]")) return text;
                    }
                }
            }
            Bitmap image =
                    ImageDecoder.decodeBitmap(
                            ImageDecoder.createSource(resolver, uri),
                            (decoder, info, src) -> {
                                decoder.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
                                int longest =
                                        Math.max(
                                                info.getSize().getWidth(),
                                                info.getSize().getHeight());
                                if (longest > 1800)
                                    decoder.setTargetSampleSize(1 + (longest - 1) / 1800);
                            });
            int width = image.getWidth(), height = image.getHeight();
            int[] pixels = new int[width * height];
            image.getPixels(pixels, 0, width, 0, 0, width, height);
            image.recycle();
            RGBLuminanceSource source = new RGBLuminanceSource(width, height, pixels);
            return new QRCodeReader()
                    .decode(new BinaryBitmap(new HybridBinarizer(source)))
                    .getText();
        } catch (Exception e) {
            return null;
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        scanner.resume();
    }

    @Override
    protected void onPause() {
        scanner.pause();
        super.onPause();
    }
}
