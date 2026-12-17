package dev.direct.codex;

import android.app.Instrumentation;
import android.content.*;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.view.*;
import android.widget.TextView;
import java.io.*;
import java.util.concurrent.TimeUnit;

final class ExportCacheCheck {
    private static void check(boolean ok) { if (!ok) throw new AssertionError("Export cache check failed"); }
    private static File copy(File cache,long bytes,long age) throws Exception {
        File f=ExportCache.begin(cache,"sample.txt",bytes);
        try (RandomAccessFile out=new RandomAccessFile(f,"rw")) { out.setLength(bytes); }
        check(f.getParentFile().setLastModified(System.currentTimeMillis()-age));
        return f;
    }
    private static TextView button(View v) {
        if (v instanceof TextView t && t.getText().toString().startsWith("Clear file cache")) return t;
        if (v instanceof ViewGroup group) for(int i=0;i<group.getChildCount();i++) {
            TextView result=button(group.getChildAt(i));
            if (result!=null) return result;
        }
        return null;
    }
    private static void drain(Instrumentation t) throws Exception {
        t.waitForIdleSync();
        ExportCache.worker.submit(()->{}).get(5,TimeUnit.SECONDS);
        t.waitForIdleSync();
    }
    static void run(Instrumentation test) throws Exception {
        Context app=test.getTargetContext();
        File cache=app.getCacheDir();
        check(!new File(cache,"exports").exists() || new File(cache,"exports").list().length==0);
        long hour=ExportCache.HOUR;
        check(!ExportCache.due(hour,1) && ExportCache.due(hour+1,1));
        File first=copy(cache,10,3*hour);
        ExportCache.release(first);
        File expired=copy(cache,2,25*hour);
        check(expired.exists());
        ExportCache.release(expired);
        check(!expired.exists() && first.exists());
        File newest=copy(cache,ExportCache.LIMIT,0);
        ExportCache.release(newest);
        check(newest.exists() && !first.exists());
        check(newest.getParentFile().setLastModified(System.currentTimeMillis()-25*hour));
        ExportCache.foreground(cache,false);
        check(newest.exists());
        ExportCache.foreground(cache,true);
        check(!newest.exists());
        File writer=copy(cache,20,0);
        check(ExportCache.trim(cache,true)==20);
        Uri uri=ExportProvider.getUriForFile(app,app.getPackageName()+".exports",writer);
        ContentResolver resolver=app.getContentResolver();
        ParcelFileDescriptor one=resolver.openFileDescriptor(uri,"r"),two=resolver.openFileDescriptor(uri,"r");
        ExportCache.release(writer);
        one.close();
        drain(test);
        check(ExportCache.trim(cache,true)==20 && writer.exists());
        two.close();
        drain(test);
        Ui ui=(Ui)test.startActivitySync(new Intent(app,MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            drain(test);
            test.runOnMainSync(()->{
                TextView clear=button(ui.getWindow().getDecorView());
                check(clear!=null && clear.isShown() && clear.isEnabled() && clear.getText().toString().contains("20"));
                clear.performClick();
            });
            drain(test);
            check(!writer.exists() && ExportCache.size(cache)==0);
        } finally { test.runOnMainSync(ui::finish); }
    }
}
