package dev.direct.codex;

import android.app.Dialog;
import android.view.*;
import android.webkit.WebView;
import android.widget.*;
import java.util.Locale;
import java.util.concurrent.Executor;

import static dev.direct.codex.Ui.*;

/** One read-only window for a link on the paired computer. */
final class FileViewer {
    final Ui ui;
    final RemoteFile file;
    final Executor network;
    final Dialog dialog;
    final LinearLayout toolbar,body;
    private Runnable dispose=()->{};

    static void open(Ui ui,RemoteFile file,int line,Executor network) {
        if (ui.isFinishing() || ui.isDestroyed()) return;
        String name=file.name.toLowerCase(Locale.ROOT);
        int dot=name.lastIndexOf('.');
        String ext=dot>0?name.substring(dot+1):"";
        String type=file.mime;
        boolean page=type.equals("text/html") || type.equals("image/svg+xml") || ext.matches("html?|svg");
        boolean video=type.startsWith("video/") || ext.matches("mp4|webm|mkv|mov|m4v|3gp");
        boolean audio=type.startsWith("audio/") || ext.matches("ogg|opus|flac|wav|mp3|m4a|aac|oga");
        boolean photo=type.startsWith("image/") || ext.matches("jpe?g|png|webp|gif|bmp|heif|heic|avif");
        boolean md=type.equals("text/markdown") || ext.matches("md|markdown|mdown");
        boolean text=md || type.startsWith("text/") || type.endsWith("+json") || type.endsWith("+xml") ||
            type.matches("application/(json|xml|javascript|yaml|toml|sql|x-ndjson)") ||
            ext.matches("log|txt|csv|tsv|jsonl?|xml|ya?ml|toml|ini|cfg|conf|properties|env|diff|patch|sql|tex|sh|bash|zsh|ps1|bat|cmd|[ch](pp|xx)?|cc|hpp|m|mm|rs|go|java|kt|kts|scala|rb|lua|r|php|pyi?|swift|css|scss|less|svelte|vue|[cm]?[jt]sx?|cs|dart|gradle|gitignore|dockerignore") ||
            dot<=0;
        if (!page && !video && !audio && !photo && !text) {
            FileActions.menu(ui,file,network);
            return;
        }
        FileViewer viewer=new FileViewer(ui,file,network);
        try {
            if (page) {
                WebView web=LocalPreview.create(viewer);
                ui.flex(viewer.body,web);
                viewer.dispose=()->{
                    web.stopLoading();
                    viewer.body.removeView(web);
                    web.destroy();
                };
            } else if (video || audio) {
                FilePlayback player=new FilePlayback(viewer,video);
                viewer.dispose=player::release;
                player.load();
            } else if (photo) {
                PhotoViewer picture=new PhotoViewer(ui);
                picture.setContentDescription(file.name);
                FrameLayout stage=ui.flex(viewer.body,new FrameLayout(ui));
                stage.addView(picture,FULL,FULL);
                viewer.dispose=picture::clear;
                picture.load(viewer,stage);
            } else {
                FileText content=new FileText(viewer,md,line);
                viewer.dispose=content::close;
                content.load();
            }
        } catch (RuntimeException error) {
            viewer.failed("Preview unavailable.");
        }
    }

    private FileViewer(Ui ui,RemoteFile file,Executor network) {
        this.ui=ui;
        this.file=file;
        this.network=network;
        dialog=new Dialog(ui,android.R.style.Theme_Material_Light_NoActionBar) {
            @Override public boolean dispatchTouchEvent(MotionEvent event) {
                return ui.dispatchSelection(event) || super.dispatchTouchEvent(event);
            }
        };
        LinearLayout root=ui.box(false);
        root.setBackgroundColor(BG);
        toolbar=ui.fill(root,ui.box(true));
        ui.padding(toolbar,6,4);
        toolbar.addView(ui.icon("back","Close file",TEXT,dialog::dismiss));
        TextView title=ui.flex(toolbar,ui.single(file.name,17,TEXT,true));
        title.setTooltipText(file.path);
        TextView options=ui.button("⋮",0,TEXT,()->FileActions.menu(ui,file,network));
        options.setTextSize(24);
        options.setContentDescription("File options");
        ui.add(toolbar,options,ui.dp(48),ui.dp(48),0);
        ui.line(root);
        body=ui.flex(root,ui.box(false));
        root.setOnApplyWindowInsetsListener((v,insets)->{
            v.setPadding(insets.getSystemWindowInsetLeft(),insets.getSystemWindowInsetTop(),
                insets.getSystemWindowInsetRight(),insets.getSystemWindowInsetBottom());
            return insets;
        });
        dialog.setContentView(root);
        dialog.getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        dialog.setOnDismissListener(d->{
            ui.releaseMessage();
            dispose.run();
        });
        dialog.show();
        FileActions.track(ui,dialog);
    }

    void update(Runnable r) {
        ui.runOnUiThread(()->{
            if (dialog.isShowing() && !ui.isDestroyed()) r.run();
        });
    }

    void failed(String reason) {
        if (!dialog.isShowing()) return;
        toolbar.setVisibility(View.VISIBLE);
        dispose.run();
        dispose=()->{};
        body.removeAllViews();
        body.setBackgroundColor(BG);
        body.setGravity(Gravity.CENTER);
        TextView error=ui.label(reason,16,MUTED,false);
        error.setGravity(Gravity.CENTER);
        ui.padding(error,20,16);
        ui.fill(body,error);
        ui.add(body,ui.button("File options",PALE,GREEN,()->FileActions.menu(ui,file,network)),WRAP,WRAP,0);
    }
}
