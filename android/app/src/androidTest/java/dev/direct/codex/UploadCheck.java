package dev.direct.codex;

import android.app.Instrumentation;
import android.content.*;
import android.graphics.*;
import android.net.Uri;
import android.provider.MediaStore;
import java.io.*;
import java.util.*;
import org.json.*;

// Run with the disposable, loopback-only TestPhoneUpload server.
final class UploadCheck {
    static String run(Instrumentation test,String fixture) throws Exception {
        String[] args=fixture.split(":");
        Pc host=new Pc("10.0.2.2:"+args[0],"upload-test",Base64.getUrlDecoder().decode(args[1]));
        ContentResolver resolver=test.getTargetContext().getContentResolver();
        List<Uri> owned=new ArrayList<>();
        try {
            // Synthetic 96 x 72 HEIC gradient.
            Uri heic=create(resolver,owned,"sample.heic","image/heic");
            try(OutputStream out=resolver.openOutputStream(heic)) {
                out.write(Base64.getDecoder().decode("AAAAHGZ0eXBoZWljAAAAAG1pZjFoZWljbWlhZgAAAUJtZXRhAAAAAAAAACFoZGxyAAAAAAAAAABwaWN0AAAAAAAAAAAAAAAAAAAAAA5waXRtAAAAAAABAAAAImlsb2MAAAAAREAAAQABAAAAAAFmAAEAAAAAAAAANgAAACNpaW5mAAAAAAABAAAAFWluZmUCAAAAAAEAAGh2YzEAAAAAwmlwcnAAAACkaXBjbwAAAHhodmNDAQNwAAAAAAAAAAAAHvAA/P34+AAADwNgAAEAGEABDAH//wNwAAADAJAAAAMAAAMAHroCQGEAAQArQgEBA3AAAAMAkAAAAwAAAwAeoDCBJZbqSSmubgIaDAgAAAMAyAAAAwAIQGIAAQAHRAHBcrAiQAAAABRpc3BlAAAAAAAAAGAAAABIAAAAEHBpeGkAAAAAAwgICAAAABZpcG1hAAAAAAAAAAEAAQOBAgMAAAA+bWRhdAAAADIoAa8TgOYi8cgavb7Ws18u9ZLJkvy2OZfHPF+RNpqxksEHeZsjjXlYkUspaUle89PJgA=="));
            }
            Attachment source=new Attachment(resolver,heic);
            JSONObject photo=Attachment.encode(resolver,List.of(source),true,true,host).getJSONObject(0);
            byte[] data=Base64.getDecoder().decode(photo.getString("data"));
            try(InputStream in=resolver.openInputStream(heic)) {
                if(!photo.getString("name").equals(source.name) || photo.getBoolean("image")
                    || !photo.getBoolean("photoPreview") || !Arrays.equals(data,in.readAllBytes()))
                    throw new AssertionError("HEIC original");
            }
            JSONObject legacy=Attachment.encode(resolver,List.of(source),true,false,host).getJSONObject(0);
            if(legacy.has("frame") || legacy.has("photoPreview") || !legacy.getString("data").equals(photo.getString("data")))
                throw new AssertionError("legacy companion");
            for(String mime:List.of("image/webp","audio/mpeg","video/mp4")) {
                Uri uri=create(resolver,owned,"unsupported sample."+mime.split("/")[1],mime);
                byte[] raw={1,2,3,4};
                try(OutputStream out=resolver.openOutputStream(uri)) {out.write(raw);}
                Attachment file=new Attachment(resolver,uri);
                JSONObject part=Attachment.encode(resolver,List.of(file),true,true,host).getJSONObject(0);
                if(part.getBoolean("image") || !part.getString("name").equals(file.name)
                    || !Arrays.equals(raw,Base64.getDecoder().decode(part.getString("data"))))
                    throw new AssertionError("original lost: "+mime);
            }
            Uri png=create(resolver,owned,"big.png","image/png");
            Bitmap noise=Bitmap.createBitmap(1800,1700,Bitmap.Config.ARGB_8888);
            noise.setHasAlpha(false);
            int[] row=new int[1800];
            Random random=new Random(1);
            for(int y=0;y<1700;y++) {
                for(int x=0;x<1800;x++) row[x]=random.nextInt() | 0xff000000;
                noise.setPixels(row,0,1800,0,y,1800,1);
            }
            try(OutputStream out=resolver.openOutputStream(png)) {
                if(!noise.compress(Bitmap.CompressFormat.PNG,100,out)) throw new AssertionError("PNG fixture");
            }
            noise.recycle();
            Attachment original=new Attachment(resolver,png);
            if(original.size<=8<<20) throw new AssertionError("small fixture");
            for(int mb:new int[]{10,33}) {
                Uri uri=create(resolver,owned,"large"+mb+".bin","application/octet-stream");
                byte[] block=new byte[65536];
                try(OutputStream out=resolver.openOutputStream(uri)) {
                    for(int i=0;i<mb*16;i++) {
                        Arrays.fill(block,(byte)i);
                        out.write(block);
                    }
                }
                Attachment f=new Attachment(resolver,uri);
                if(mb==33) checkConfirmation(test,f);
                JSONArray files=Attachment.encode(resolver,mb==10?List.of(f,original):List.of(f),true,true,host);
                files.put(photo);
                Uri doc=create(resolver,owned,mb==10?"page one.pdf":"notes.md",mb==10?"application/pdf":"text/markdown");
                try(OutputStream out=resolver.openOutputStream(doc)) {
                    if(mb==10) {
                        var pdf=new android.graphics.pdf.PdfDocument();
                        try {
                            var page=pdf.startPage(new android.graphics.pdf.PdfDocument.PageInfo.Builder(320,400,1).create());
                            page.getCanvas().drawColor(Color.GREEN);
                            pdf.finishPage(page);
                            pdf.writeTo(out);
                        } finally {pdf.close();}
                    } else out.write("# Markdown".getBytes());
                }
                files.put(Attachment.encode(resolver,List.of(new Attachment(resolver,doc)),true,true,host,true).getJSONObject(0));
                host.post("/queue",new JSONObject().put("id","11111111-1111-1111-1111-111111111111")
                    .put("action","edit").put("itemId","item"+mb).put("requestId",UUID.randomUUID().toString())
                    .put("revision",args[mb==10?2:3]).put("text","sample").put("files",files));
            }
            JSONArray queue=host.post("/fixture",new JSONObject()).getJSONArray("queue");
            for(int i=0;i<2;i++) {
                JSONObject item=queue.getJSONObject(i);
                int slot=3-i;
                Attachment stored=Attachment.stored(host,"11111111-1111-1111-1111-111111111111",item,slot,
                    item.getJSONArray("attachments").getString(slot),true);
                if(stored.size<=0) throw new AssertionError("missing card metadata");
                if(i==0) {
                    Bitmap page=stored.preview(resolver,320);
                    if(page==null || Color.green(page.getPixel(5,5))<220 || Color.red(page.getPixel(5,5))>30)
                        throw new AssertionError("PDF thumbnail");
                } else if(!"# Markdown".equals(stored.excerpt(resolver))) throw new AssertionError("MD preview");
            }
            return "HEIC and 10/33 MiB transfers passed";
        } finally {
            for(Uri uri:owned) resolver.delete(uri,null,null);
        }
    }
    private static void checkConfirmation(Instrumentation test,Attachment file) throws Exception {
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            var method=MainActivity.class.getDeclaredMethod("confirmUpload",List.class,Runnable.class);
            method.setAccessible(true);
            var sends=new java.util.concurrent.atomic.AtomicInteger();
            for(int button:new int[]{android.R.id.button2,android.R.id.button1}) {
                test.runOnMainSync(()->{
                    try {method.invoke(ui,List.of(file),(Runnable)sends::incrementAndGet);}
                    catch(Exception e) {throw new AssertionError(e);}
                });
                test.waitForIdleSync();
                Thread.sleep(400);
                test.runOnMainSync(()->{
                    if(sends.get()!=0) throw new AssertionError("sent without approval");
                    for(var root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                        android.view.View v=root.findViewById(button);
                        if(v!=null && v.isShown()) {v.performClick();return;}
                    }
                    throw new AssertionError("confirmation missing");
                });
                test.waitForIdleSync();
            }
            if(sends.get()!=1) throw new AssertionError("approval count");
        } finally {test.runOnMainSync(ui::finish);}
    }

    static Uri create(ContentResolver r,List<Uri> owned,String name,String type) {
        ContentValues values=new ContentValues();
        values.put("_display_name",name);
        values.put("mime_type",type);
        Uri uri=r.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI,values);
        owned.add(uri);
        return uri;
    }
}
