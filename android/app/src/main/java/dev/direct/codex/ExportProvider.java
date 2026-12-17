package dev.direct.codex;

import android.content.Context;
import android.net.Uri;
import android.os.*;
import java.io.*;
import java.util.List;

public final class ExportProvider extends androidx.core.content.FileProvider {
    // Observe the receiving process closing each descriptor, even after the chooser returns.
    @Override public ParcelFileDescriptor openFile(Uri uri,String mode) throws FileNotFoundException {
        Context app=getContext();
        List<String> parts=uri.getPathSegments();
        if (!"r".equals(mode) || parts.size()!=3 || !"shared".equals(parts.get(0)) ||
            !parts.get(1).matches("[a-f0-9-]{36}") || parts.get(2).contains("/"))
            throw new FileNotFoundException("Invalid export");
        File file=new File(new File(app.getCacheDir(),"exports/"+parts.get(1)),parts.get(2));
        synchronized (ExportCache.class) {
            try {
                File root=new File(app.getCacheDir().getCanonicalFile(),"exports");
                File expected=new File(new File(root,parts.get(1)),parts.get(2));
                if (!file.isFile() || !expected.equals(file.getCanonicalFile()) ||
                    !uri.equals(getUriForFile(app,app.getPackageName()+".exports",file)))
                    throw new FileNotFoundException("Export unavailable");
                ParcelFileDescriptor fd=ParcelFileDescriptor.open(file,ParcelFileDescriptor.MODE_READ_ONLY,
                    new Handler(Looper.getMainLooper()),error->ExportCache.worker.execute(()->ExportCache.release(file)));
                ExportCache.retain(file);
                return fd;
            } catch (IOException e) {
                throw new FileNotFoundException("Export unavailable");
            }
        }
    }
}
