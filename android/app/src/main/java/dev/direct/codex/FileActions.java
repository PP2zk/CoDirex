package dev.direct.codex;

import android.app.*;
import android.content.*;
import android.net.Uri;
import android.widget.ProgressBar;
import android.widget.LinearLayout;

import java.io.*;
import java.lang.ref.WeakReference;
import java.net.*;
import java.util.*;
import java.util.concurrent.Executor;
import java.util.regex.*;

final class FileActions {
    private static final int SAVE=74, CHOOSER=75;
    private static final Pattern LINE=Pattern.compile("(?i)(?:#L|:)([1-9][0-9]{0,8})(?::[0-9]+|C[0-9]+|-L?[0-9]+)?$");
    private final Ui ui;
    private final List<WeakReference<Dialog>> dialogs=new ArrayList<>();
    private RemoteFile current, saving;
    private Executor savePool;
    private int generation;

    FileActions(Ui ui) { this.ui=ui; }

    static void track(Ui ui,Dialog dialog) {
        ui.documents.dialogs.removeIf(ref->ref.get()==null);
        ui.documents.dialogs.add(new WeakReference<>(dialog));
    }

    void clear() {
        generation++;
        finishHandoff();
        if (current!=null) current.revoke();
        current=saving=null;
        for (WeakReference<Dialog> ref:dialogs) {
            Dialog d=ref.get();
            if (d!=null && d.isShowing()) d.dismiss();
        }
        dialogs.clear();
    }

    static int lineNumber(String target) {
        Matcher m=LINE.matcher(target);
        return m.find()?Integer.parseInt(m.group(1)):0;
    }

    void open(Pc pc,String thread,String turn,String item,boolean streaming,String target,Executor pool) {
        Uri web=Uri.parse(target).normalizeScheme();
        if ("https".equals(web.getScheme()) || "http".equals(web.getScheme())) {
            if (web.getHost()==null || web.getHost().isEmpty()) { ui.toast("Invalid web address."); return; }
            try { ui.startActivity(new Intent(Intent.ACTION_VIEW,web).addCategory(Intent.CATEGORY_BROWSABLE)); }
            catch (RuntimeException e) { ui.toast("No app can open this web link."); }
            return;
        }
        if (streaming || turn.isEmpty() || item.isEmpty()) {
            ui.toast("Open this file after the message finishes."); return;
        }
        if (pc==null) { ui.toast("Connect to the computer first."); return; }
        int session=++generation;
        AlertDialog wait=progress("Opening file…");
        pool.execute(()->{
            try {
                RemoteFile file=new RemoteFile(pc,thread,turn,item,target);
                ui.runOnUiThread(()->{
                    if (generation!=session || !wait.isShowing() || ui.isDestroyed()) { file.revoke(); return; }
                    wait.dismiss();
                    current=file;
                    if (downloadOnly(file)) menu(ui,file,pool);
                    else FileViewer.open(ui,file,lineNumber(target),pool);
                });
            } catch (Exception e) {
                ui.runOnUiThread(()->{
                    if (generation==session && wait.isShowing()) {
                        wait.dismiss();
                        ui.toast(error(e));
                    }
                });
            }
        });
    }

    private static String error(Exception e) {
        if (e instanceof SocketTimeoutException) return "File request timed out.";
        if (e instanceof SocketException || e instanceof UnknownHostException) return "Cannot reach the computer.";
        return e.getMessage()==null?"Could not open the file.":e.getMessage();
    }

    private AlertDialog progress(String message) {
        LinearLayout row=ui.box(true);
        ui.padding(row,24,22);
        row.addView(new ProgressBar(ui),ui.dp(28),ui.dp(28));
        ui.gap(row,16);
        ui.flex(row,ui.label(message,16,Ui.TEXT,false));
        AlertDialog d=new AlertDialog.Builder(ui).setView(row)
            .setNegativeButton("Cancel",(dialog,which)->dialog.cancel()).show();
        track(ui,d);
        return d;
    }

    static boolean downloadOnly(RemoteFile f) {
        String name=f.name.toLowerCase(Locale.ROOT);
        if (name.matches(".*\\.(exe|msi|apk|apks|xapk|aab|msix|appx|com|dll|so|dylib|scr|lnk|url|jar|dex|class|bin|iso|dmg|sys|drv|cpl|reg|deb|rpm)$")) return true;
        return f.mime.equals("application/vnd.android.package-archive") ||
            f.mime.equals("application/x-msdownload") || f.mime.equals("application/x-executable");
    }

    static void menu(Ui ui,RemoteFile file,Executor pool) {
        FileActions owner=ui.documents;
        boolean saveOnly=downloadOnly(file) || file.mime.equals("application/octet-stream");
        String[] choices=saveOnly ? new String[]{"Save a copy","Copy path"} :
            new String[]{"Open with…","Save a copy","Copy path","Share"};
        AlertDialog d=new AlertDialog.Builder(ui).setTitle(file.name).setItems(choices,(dialog,index)->{
            if (owner.current!=file) return;
            switch (choices[index]) {
                case "Save a copy" -> owner.save(file,pool);
                case "Copy path" -> {
                    ui.getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("Path",file.path.replace('/','\\')));
                    if (android.os.Build.VERSION.SDK_INT<33) ui.toast("Path copied");
                }
                default -> owner.transfer(file,pool,null,choices[index].equals("Share"));
            }
        }).setNegativeButton("Cancel",null).show();
        track(ui,d);
    }

    void saveMedia(FileViewer viewer,String path) {
        RemoteFile page=viewer.file;
        if (current!=page || saving!=null || !viewer.dialog.isShowing()) return;
        AlertDialog wait=progress("Preparing download…");
        viewer.network.execute(()->{
            try {
                RemoteFile media=page.embeddedMedia(path);
                ui.runOnUiThread(()->{
                    if (!wait.isShowing()) return;
                    wait.dismiss();
                    if (current==page && viewer.dialog.isShowing() && !page.revoked()) save(media,viewer.network);
                });
            } catch (Exception e) {
                ui.runOnUiThread(()->{
                    if (wait.isShowing()) { wait.dismiss(); ui.toast(error(e)); }
                });
            }
        });
    }

    private void save(RemoteFile file,Executor pool) {
        if (saving!=null) return;
        saving=file;
        savePool=pool;
        try {
            ui.startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType(file.mime).putExtra(Intent.EXTRA_TITLE,file.name),SAVE);
        } catch (ActivityNotFoundException e) { saving=null; ui.toast("No file manager is available."); }
    }

    boolean result(int code,int result,Intent data) {
        if (code==CHOOSER) { finishHandoff(); return true; }
        if (code!=SAVE) return false;
        RemoteFile file=saving; saving=null;
        if (file!=null && file.document==current && result==Activity.RESULT_OK && data!=null && data.getData()!=null)
            transfer(file,savePool,data.getData(),false);
        return true;
    }

    private File handoff;

    private void finishHandoff() {
        File file=handoff;
        handoff=null;
        if (file!=null) ExportCache.worker.execute(()->ExportCache.release(file));
    }

    private void transfer(RemoteFile file,Executor pool,Uri destination,boolean share) {
        AlertDialog wait=progress(destination==null?"Preparing file…":"Saving a copy…");
        java.util.concurrent.atomic.AtomicBoolean cancel=new java.util.concurrent.atomic.AtomicBoolean();
        wait.setOnCancelListener(d->cancel.set(true));
        pool.execute(()->{
            File local=null;
            try {
                if (destination==null) {
                    local=ExportCache.begin(ui.getCacheDir(),file.name,file.size);
                }
                try (InputStream in=file.open(); OutputStream out=local!=null?new FileOutputStream(local):
                    ui.getContentResolver().openOutputStream(destination,"wt")) {
                    if (out==null) throw new IOException("Cannot save to this location.");
                    byte[] buf=new byte[65536];
                    long total=0;
                    for (int n;(n=in.read(buf))!=-1;) {
                        if (cancel.get() || file.revoked()) throw new InterruptedIOException("Transfer cancelled.");
                        out.write(buf,0,n); total+=n;
                    }
                    if (file.size>=0 && total!=file.size) throw new IOException("The file changed during transfer.");
                }
                Uri exported=local==null?null:ExportProvider.getUriForFile(ui,ui.getPackageName()+".exports",local);
                File copy=local;
                if (copy!=null) ExportCache.trim(ui.getCacheDir(),false);
                ui.runOnUiThread(()->{
                    if (!wait.isShowing() || current!=file.document || ui.isDestroyed()) {
                        if (copy!=null) ExportCache.worker.execute(()->ExportCache.discard(copy));
                        return;
                    }
                    wait.dismiss();
                    if (exported==null) { ui.toast("Copy saved"); return; }
                    Intent intent=share?new Intent(Intent.ACTION_SEND).setType(file.mime)
                        .putExtra(Intent.EXTRA_STREAM,exported):new Intent(Intent.ACTION_VIEW).setDataAndType(exported,file.mime);
                    intent.setClipData(ClipData.newRawUri(file.name,exported));
                    intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                    handoff=copy;
                    try { ui.startActivityForResult(Intent.createChooser(intent,share?"Share":"Open with"),CHOOSER); }
                    catch (RuntimeException e) { finishHandoff(); ui.toast("No compatible app. Try Save a copy."); }
                });
            } catch (Exception e) {
                if (local!=null) ExportCache.discard(local);
                ui.runOnUiThread(()->{if (wait.isShowing()) { wait.dismiss(); ui.toast(error(e)); }});
            }
        });
    }
}
