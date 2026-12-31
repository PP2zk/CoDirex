package dev.direct.codex;

import android.app.Instrumentation;
import android.content.Intent;
import android.graphics.*;
import android.view.View;
import android.widget.*;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicReference;

final class DiagramCheck {
    static String run(Instrumentation test,String input) throws Exception {
        Ui ui=(Ui)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        Markdown markdown=new Markdown(ui);
        String example=input.equals("yes")?"flowchart TD\nA[开始] --> B[Finish]":
            new String(android.util.Base64.decode(input,0),StandardCharsets.UTF_8);
        StringBuilder results=new StringBuilder();
        Bitmap first=null;
        for (String body:new String[]{example,example,"sequenceDiagram\nAlice->>Bob: Hello",
                "stateDiagram-v2\n[*] --> Ready","mindmap\n  root\n    Leaf",
                "gantt\ndateFormat YYYY-MM-DD\nTask :2025-01-01, 1d","invalid diagram"}) {
            boolean valid=!body.equals("invalid diagram");
            long start=android.os.SystemClock.elapsedRealtime();
            LinearLayout row=ui.box(false);
            java.util.concurrent.atomic.AtomicBoolean fallback=new java.util.concurrent.atomic.AtomicBoolean();
            AtomicReference<Bitmap> got=new AtomicReference<>();
            test.runOnMainSync(()->{
                ui.padding(row,20,20);
                if (results.length()==0) ui.setContentView(row);
                markdown.render(row,"~~~mermaid\n"+body+"\n~~~");
                if (results.length()>0) ui.setContentView(row);
            });
            for (int i=0;i<150;i++) {
                Thread.sleep(100);
                test.runOnMainSync(()->{
                    LinearLayout card=(LinearLayout)row.getChildAt(0);
                    fallback.set(card.getChildAt(1).isShown());
                    ImageView image=(ImageView)card.getChildAt(2);
                    if (image.isShown() && image.getWidth()>0)
                        got.set(((android.graphics.drawable.BitmapDrawable)image.getDrawable()).getBitmap());
                });
                if (got.get()!=null || fallback.get()) break;
            }
            Bitmap bitmap=got.get();
            if (valid!=(bitmap!=null) || valid==fallback.get()) throw new AssertionError("Unexpected preview "+results);
            if (!valid) continue;
            results.append(bitmap.getWidth()+"x"+bitmap.getHeight()+"@"+
                (android.os.SystemClock.elapsedRealtime()-start)+"ms ");
            if (first==null) {
                first=bitmap;
                try (var out=ui.openFileOutput("diagram.png",0)) { bitmap.compress(Bitmap.CompressFormat.PNG,100,out); }
                Bitmap capture=Bitmap.createBitmap(row.getWidth(),row.getHeight(),Bitmap.Config.ARGB_8888);
                test.runOnMainSync(()->{
                    Canvas canvas=new Canvas(capture);
                    canvas.drawColor(Ui.BG);
                    row.draw(canvas);
                    LinearLayout card=(LinearLayout)row.getChildAt(0);
                    View toggle=((LinearLayout)card.getChildAt(0)).getChildAt(1);
                    toggle.performClick();
                    HorizontalScrollView source=(HorizontalScrollView)card.getChildAt(1);
                    if (!source.isShown() || !body.replace("\r\n","\n").contentEquals(((TextView)source.getChildAt(0)).getText()))
                        throw new AssertionError("Source changed");
                    toggle.performClick();
                    if (!card.getChildAt(2).performClick()) throw new AssertionError("No viewer");
                });
                try (var out=ui.openFileOutput("card.png",0)) { capture.compress(Bitmap.CompressFormat.PNG,100,out); }
                test.waitForIdleSync();
                test.sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK);
            } else if (body.equals(example) && bitmap!=first) throw new AssertionError("Cache missed");
        }
        test.runOnMainSync(()->{
            for (String code:new String[]{"~~~java\nx\n~~~","~~~mermaid\nflowchart TD\nA-->B"}) {
                LinearLayout row=ui.box(false);
                markdown.render(row,code);
                if (((LinearLayout)row.getChildAt(0)).getChildCount()!=2) throw new AssertionError("Unexpected diagram");
            }
            ui.finish();
        });
        return results.toString();
    }
}
