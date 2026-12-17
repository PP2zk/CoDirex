package dev.direct.codex;

import android.content.ContentResolver;
import android.database.Cursor;
import android.net.Uri;
import android.media.MediaMetadataRetriever;
import android.graphics.*;
import android.graphics.pdf.PdfRenderer;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import java.nio.charset.StandardCharsets;
import android.provider.OpenableColumns;
import java.io.*;
import java.util.*;
import org.json.*;

final class Attachment {
    final Uri uri;
    final String name;
    final boolean image, video, pdf, text;
    final String kind;
    final long size;
    interface DocumentSource { JSONObject load() throws Exception; }
    private final DocumentSource document;

    // Stored cards never hold an upload URI or enter the list of new uploads.
    Attachment(String name,long size,DocumentSource document) {
        this.name=name;
        this.size=size;
        this.document=document;
        uri=null;
        image=video=false;
        String ext=extension(name);
        pdf=ext.equals("PDF");
        text=!pdf && document!=null;
        kind=ext.matches("[A-Z0-9]{1,8}")?ext:"File";
    }

    static Attachment stored(Pc host,String threadId,JSONObject item,int index,String name,boolean queued) {
        JSONObject docs=item.optJSONObject("documents");
        long size=docs==null?-1:docs.optLong(Integer.toString(index),-1);
        if(size<0) return new Attachment(name,-1,null);
        String id=item.optString("id"), reference=item.optString(queued?"revision":"sourceTurn");
        return new Attachment(name,size,new Attachment.DocumentSource() {
            JSONObject data;
            public synchronized JSONObject load() throws Exception {
                if(data==null) data=host.post("/document",new JSONObject().put("id",threadId)
                    .put("itemId",id).put("queued",queued).put(queued?"revision":"turnId",reference).put("imageIndex",index));
                return data;
            }
        });
    }

    private static String extension(String name) {
        return name.lastIndexOf('.')>0?name.substring(name.lastIndexOf('.')+1).toUpperCase(Locale.ROOT):"";
    }

    Attachment(ContentResolver resolver, Uri uri) throws IOException {
        if (uri==null || !"content".equals(uri.getScheme())) throw new IOException();
        this.uri=uri;
        document=null;
        String display=null;
        long bytes=-1;
        try (Cursor cursor=resolver.query(uri,new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE},null,null,null)) {
            if (cursor!=null && cursor.moveToFirst()) {
                display=cursor.getString(cursor.getColumnIndexOrThrow(OpenableColumns.DISPLAY_NAME));
                int index=cursor.getColumnIndex(OpenableColumns.SIZE);
                if (index>=0 && !cursor.isNull(index)) bytes=cursor.getLong(index);
            }
        }
        if (display==null || display.isEmpty()) throw new IOException();
        name=display;
        if(bytes<0) {
            try(InputStream in=resolver.openInputStream(uri)) {
                if(in==null) throw new IOException();
                bytes=0;
                byte[] buffer=new byte[65536];
                for(int n;bytes<=MAX && (n=in.read(buffer))!=-1;) bytes+=n;
            }
        }
        size=bytes;
        String type=resolver.getType(uri);
        image=(type!=null && type.startsWith("image/")) || name.toLowerCase(Locale.ROOT).matches(".*[.](png|jpe?g|gif|webp|heic|heif|avif|bmp)");
        String ext=extension(name);
        video=!image && ((type!=null && type.startsWith("video/")) ||
            ext.matches("MP4|M4V|MOV|MKV|WEBM|3GP|AVI|MPEG|MPG|MTS|M2TS"));
        pdf="application/pdf".equals(type) || ext.equals("PDF");
        text=(type!=null && type.startsWith("text/")) ||
            ext.matches("TXT|MD|CSV|JSON|JSONL|LOG|XML|YAML|YML|PY|JS|TS|JAVA|GO|KT|CPP|C|RS|SH|PS1|SQL|HTML|CSS");
        kind=ext.matches("[A-Z0-9]{1,8}")?ext:image?"Image":video?"Video":pdf?"PDF":text?"Text":"File";
    }

    // Preview and upload use independent reads of the original URI.
    Bitmap preview(ContentResolver resolver,int edge) throws IOException {
        if (uri==null) {
            if(document==null) return null;
            try {
                JSONObject data=document.load();
                if(!data.optBoolean("pdf") || data.isNull("jpeg")) return null;
                byte[] bytes=Base64.getDecoder().decode(data.getString("jpeg"));
                BitmapFactory.Options opts=new BitmapFactory.Options();
                opts.inJustDecodeBounds=true;
                BitmapFactory.decodeByteArray(bytes,0,bytes.length,opts);
                if(opts.outWidth>2048 || opts.outHeight>2048) return null;
                opts.inJustDecodeBounds=false;
                opts.inSampleSize=1;
                while(Math.max(opts.outWidth,opts.outHeight)>edge*2*opts.inSampleSize) opts.inSampleSize*=2;
                return BitmapFactory.decodeByteArray(bytes,0,bytes.length,opts);
            } catch(Exception e) {throw new IOException(e);}
        }
        if (video) return firstFrame(resolver,edge);
        if (pdf && !image) {
            try (ParcelFileDescriptor fd=resolver.openFileDescriptor(uri,"r")) {
                if (fd==null) return null;
                try (PdfRenderer doc=new PdfRenderer(fd); PdfRenderer.Page page=doc.openPage(0)) {
                    float ratio=(float)edge/Math.max(page.getWidth(),page.getHeight());
                    Bitmap bitmap=Bitmap.createBitmap(Math.max(1,Math.round(page.getWidth()*ratio)),
                        Math.max(1,Math.round(page.getHeight()*ratio)),Bitmap.Config.ARGB_8888);
                    bitmap.eraseColor(Color.WHITE);
                    page.render(bitmap,null,null,PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY);
                    return bitmap;
                }
            }
        }
        if (!image) return null;
        return decodeImage(resolver,edge);
    }

    private Bitmap decodeImage(ContentResolver resolver,int edge) throws IOException {
        if (Build.VERSION.SDK_INT>=28) {
            return ImageDecoder.decodeBitmap(ImageDecoder.createSource(resolver,uri),(decoder,info,src)->{
                int w=info.getSize().getWidth(),h=info.getSize().getHeight();
                float ratio=Math.min(1f,(float)edge/Math.max(w,h));
                decoder.setTargetSize(Math.max(1,Math.round(w*ratio)),Math.max(1,Math.round(h*ratio)));
            });
        }
        BitmapFactory.Options opts=bounds(resolver);
        if(opts.outWidth<=0 || opts.outHeight<=0) return null;
        opts.inJustDecodeBounds=false;
        opts.inSampleSize=1;
        while (Math.max(opts.outWidth,opts.outHeight)/opts.inSampleSize>edge ||
            (long)opts.outWidth*opts.outHeight/opts.inSampleSize/opts.inSampleSize>12000000) opts.inSampleSize*=2;
        try (InputStream in=resolver.openInputStream(uri)) {return BitmapFactory.decodeStream(in,null,opts);}
    }

    private BitmapFactory.Options bounds(ContentResolver resolver) throws IOException {
        BitmapFactory.Options opts=new BitmapFactory.Options();
        opts.inJustDecodeBounds=true;
        try(InputStream in=resolver.openInputStream(uri)) {
            if(in==null) throw new IOException();
            BitmapFactory.decodeStream(in,null,opts);
        }
        return opts;
    }

    private Bitmap firstFrame(ContentResolver resolver,int edge) throws IOException {
        MediaMetadataRetriever reader=new MediaMetadataRetriever();
        try (android.content.res.AssetFileDescriptor fd=resolver.openAssetFileDescriptor(uri,"r")) {
            if (fd==null) return null;
            if (fd.getDeclaredLength()<0) reader.setDataSource(fd.getFileDescriptor());
            else reader.setDataSource(fd.getFileDescriptor(),fd.getStartOffset(),fd.getDeclaredLength());
            int width=Integer.parseInt(reader.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_WIDTH));
            int height=Integer.parseInt(reader.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_HEIGHT));
            if (width<=0 || height<=0) return null;
            if (Build.VERSION.SDK_INT>=27)
                return reader.getScaledFrameAtTime(0,MediaMetadataRetriever.OPTION_CLOSEST,edge,edge);
            if ((long)width*height>8294400L) return null;
            Bitmap frame=reader.getFrameAtTime(0,MediaMetadataRetriever.OPTION_CLOSEST);
            if (frame==null) return null;
            float scale=Math.min(1f,(float)edge/Math.max(frame.getWidth(),frame.getHeight()));
            return Bitmap.createScaledBitmap(frame,Math.max(1,Math.round(frame.getWidth()*scale)),
                Math.max(1,Math.round(frame.getHeight()*scale)),true);
        } finally { reader.release(); }
    }

    String excerpt(ContentResolver resolver) throws IOException {
        if (!text || image || video || pdf) return null;
        if(document!=null) {
            try {
                String snippet=document.load().optString("text");
                return snippet.isEmpty()?null:snippet;
            } catch(Exception e) {throw new IOException(e);}
        }
        try (Reader reader=new InputStreamReader(resolver.openInputStream(uri),StandardCharsets.UTF_8)) {
            char[] buffer=new char[4097];
            int n=0;
            while (n<buffer.length) {
                int count=reader.read(buffer,n,buffer.length-n);
                if (count<=0) break;
                n+=count;
            }
            String snippet=new String(buffer,0,Math.min(n,4096));
            if (snippet.isEmpty() || snippet.indexOf(0)>=0) return null;
            return n>4096?snippet+"…":snippet;
        }
    }

    private String encodedFrame(ContentResolver resolver) {
        try {
            Bitmap frame=preview(resolver,pdf?1440:2048);
            if (frame==null) return null;
            for (int edge:new int[]{2048,1280,800,480}) {
                float scale=Math.min(1f,(float)edge/Math.max(frame.getWidth(),frame.getHeight()));
                if (scale<1) frame=Bitmap.createScaledBitmap(frame,Math.max(1,Math.round(frame.getWidth()*scale)),
                    Math.max(1,Math.round(frame.getHeight()*scale)),true);
                ByteArrayOutputStream bytes=new ByteArrayOutputStream();
                if (frame.compress(Bitmap.CompressFormat.JPEG,85,bytes) && bytes.size()<=192*1024)
                    return Base64.getEncoder().encodeToString(bytes.toByteArray());
            }
        } catch (Exception | OutOfMemoryError ignored) { /* An unavailable preview must not block upload. */ }
        return null;
    }

    static final int LIMIT=32<<20, MAX=512<<20;
    static long total(List<Attachment> files) {
        long n=0;
        for(Attachment f:files) {
            if(f.size>MAX) return f.size;
            n+=f.size;
        }
        return n;
    }

    // Stop accumulating bytes as soon as the upload budget is exceeded.
    private static final class LimitedBytes extends ByteArrayOutputStream {
        final int limit;
        boolean overflow;
        LimitedBytes(int limit) {this.limit=limit;}
        @Override public void write(byte[] data,int off,int len) {
            if(len>limit-count) overflow=true;
            if(!overflow) super.write(data,off,len);
        }
        @Override public void write(int b) {
            if(count>=limit) overflow=true;
            if(!overflow) super.write(b);
        }
    }

    private byte[] original(ContentResolver resolver,int limit) throws IOException {
        try(InputStream in=resolver.openInputStream(uri)) {
            if(in==null) throw new IOException();
            LimitedBytes bytes=new LimitedBytes(limit);
            byte[] block=new byte[16384];
            for(int n;(n=in.read(block))!=-1;) {
                bytes.write(block,0,n);
                if(bytes.overflow) return null;
            }
            if(bytes.size()==0) throw new Pc.Failure("Empty file: "+name);
            return bytes.toByteArray();
        }
    }

    // This flag controls model input only. Upload bytes always come from the URI.
    private boolean inlineImage(ContentResolver resolver) {
        if(!image || size>LIMIT) return false;
        try {
            BitmapFactory.Options info=bounds(resolver);
            return ("image/png".equals(info.outMimeType) || "image/jpeg".equals(info.outMimeType))
                && info.outWidth>0 && info.outHeight>0 && (long)info.outWidth*info.outHeight<=24000000;
        } catch(IOException | RuntimeException ignored) {
            return false;
        }
    }

    static JSONArray encode(ContentResolver resolver,List<Attachment> files,boolean videoFrames,boolean photoPreviews,Pc host) throws Exception {
        return encode(resolver,files,videoFrames,photoPreviews,host,false);
    }

    static JSONArray encode(ContentResolver resolver,List<Attachment> files,boolean videoFrames,boolean photoPreviews,Pc host,boolean documents) throws Exception {
        long bytes=total(files);
        if(bytes>MAX) throw new Pc.Failure("Choose files totaling at most 512 MiB.");
        boolean chunks=bytes>LIMIT;
        JSONArray result=new JSONArray();
        int inline=8<<20;
        for(Attachment file:files) {
            try {
                if(file.size==0) throw new Pc.Failure("Empty file: "+file.name);
                boolean visual=file.inlineImage(resolver);
                JSONObject part=new JSONObject().put("name",file.name).put("image",visual);
                long size=file.size;
                if(!chunks && size<=inline) {
                    byte[] data=file.original(resolver,inline);
                    if(data==null || data.length!=size) throw new Pc.Failure(file.name+" changed. Select it again.");
                    inline-=data.length;
                    part.put("data",Base64.getEncoder().encodeToString(data));
                } else {
                    try(InputStream in=resolver.openInputStream(file.uri)) {
                        if(in==null) throw new IOException();
                        LiveSocket.upload(host,part,in,size,chunks);
                    }
                }
                if(photoPreviews && file.image && !visual) {
                    String preview=file.encodedFrame(resolver);
                    if(preview!=null) part.put("frame",preview).put("photoPreview",true);
                }
                if(videoFrames && file.video) part.put("frame",file.encodedFrame(resolver));
                if(documents && !file.image && !file.video) {
                    JSONObject doc=new JSONObject();
                    if(file.pdf) doc.put("pdf",true).put("jpeg",file.encodedFrame(resolver));
                    else if(file.text) {
                        try {doc.put("text",file.excerpt(resolver));}
                        catch(IOException | RuntimeException ignored) { /* Keep the original upload. */ }
                    }
                    part.put("document",doc);
                }
                result.put(part);
            } catch(Pc.Failure e) {
                throw e;
            } catch(IOException | SecurityException e) {
                throw new Pc.Failure("Cannot read "+file.name+". Remove it and select it again.");
            }
        }
        return result;
    }
}
