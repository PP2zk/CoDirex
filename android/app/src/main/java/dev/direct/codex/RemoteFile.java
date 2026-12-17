package dev.direct.codex;

import android.media.MediaDataSource;
import android.net.Uri;
import java.io.*;
import java.util.Locale;
import java.util.concurrent.TimeUnit;
import okhttp3.*;

/** One authorized reply link. Credentials never appear in a browser URL or Intent. */
final class RemoteFile {
    final String path,name,mime;
    final long size;
    final Pc host;
    private final OkHttpClient client;
    private final HttpUrl url;
    private final String tag;
    final RemoteFile document;
    private volatile boolean revoked;

    RemoteFile(Pc pc,String thread,String turn,String item,String target) throws IOException {
        this(pc,null,HttpUrl.get("https://"+pc.address+"/file").newBuilder()
            .addQueryParameter("thread",thread).addQueryParameter("turn",turn)
            .addQueryParameter("item",item).addQueryParameter("path",target).build());
    }

    private HttpUrl resourceUrl(String path) {
        return url.newBuilder().addQueryParameter("resource",path).build();
    }

    RemoteFile embeddedMedia(String asset) throws IOException {
        if (asset.isEmpty() || document!=this) throw new IOException("Invalid media link.");
        RemoteFile media=new RemoteFile(host,this,resourceUrl(asset));
        if (!media.mime.startsWith("video/") && !media.mime.startsWith("audio/"))
            throw new IOException("Only local audio and video can be saved here.");
        return media;
    }

    private RemoteFile(Pc pc,RemoteFile parent,HttpUrl target) throws IOException {
        host=pc;
        document=parent==null?this:parent;
        client=parent==null?LiveSocket.client(pc).newBuilder().readTimeout(25,TimeUnit.SECONDS).build():parent.client;
        url=target;
        try (Response r=request(true,null,-1)) {
            String encoded=r.header("X-CoDirex-Path");
            if (encoded==null) throw new IOException("Update CoDirex on the computer to open files.");
            path=Uri.decode(encoded).replace('\\','/');
            name=path.substring(path.lastIndexOf('/')+1);
            if (name.isEmpty() || name.equals(".") || name.equals("..")) throw new IOException("Invalid file name.");
            mime=type(r);
            try { size=Long.parseLong(r.header("Content-Length","-1")); }
            catch (NumberFormatException e) { throw new IOException("Invalid file size.",e); }
            tag=r.header("ETag");
        }
    }

    static String type(Response r) {
        return r.header("Content-Type","application/octet-stream").split(";",2)[0].trim().toLowerCase(Locale.ROOT);
    }

    boolean revoked() { return document.revoked; }
    void revoke() {
        document.revoked=true;
        // TLS shutdown can perform I/O, including when the activity is being destroyed.
        java.util.concurrent.CompletableFuture.runAsync(()->{
            client.dispatcher().cancelAll();
            client.connectionPool().evictAll();
        });
    }

    private Response request(boolean head,String asset,long position) throws IOException {
        if (revoked()) throw new IOException("Computer disconnected.");
        Request.Builder b=new Request.Builder().url(asset==null?url:resourceUrl(asset))
            .header("Authorization","Bearer "+host.token).header("Accept-Encoding","identity");
        if (head) b.head();
        else if (asset==null && tag!=null) b.header("If-Match",tag);
        if (position>=0) b.header("Range","bytes="+position+"-");
        Response r=client.newCall(b.build()).execute();
        LiveSocket.checkPairing(host,r);
        if (r.isSuccessful() && !revoked()) {
            if (position<0 || (r.code()==206 && r.header("Content-Range","").startsWith("bytes "+position+"-"))) return r;
            r.close();
            throw new IOException("This computer does not support seeking.");
        }
        int code=r.code();
        r.close();
        throw new IOException(switch(code) {
            case 400,405 -> "Unsupported file link. Check that the computer is up to date.";
            case 401 -> "Pair with this computer again.";
            case 403 -> "Access denied for this file.";
            case 404 -> "File not found. Check the path and computer version.";
            case 409,412 -> "The file or reply changed. Open the link again.";
            case 503 -> "The computer could not read this file.";
            default -> "Could not open the file (HTTP "+code+").";
        });
    }

    InputStream open() throws IOException { return open(null); }
    InputStream open(String resource) throws IOException { return request(false,resource,-1).body().byteStream(); }
    Response preview(String resource,long start) throws IOException { return request(false,resource,start); }

    MediaDataSource media() throws IOException {
        if (size<0) throw new IOException("Unknown media size.");
        return new MediaDataSource() {
            // Interleaved audio and video frequently revisit the same bytes.
            // Cache aligned blocks while keeping the stream open for sequential reads.
            private static final int BLOCK=128*1024;
            private final android.util.LruCache<Long,byte[]> blocks=new android.util.LruCache<>(64);
            private DataInputStream input;
            private long next;
            private boolean closed;

            @Override public long getSize() { return size; }

            private byte[] block(long base) throws IOException {
                byte[] data=blocks.get(base);
                if (data!=null) return data;
                data=new byte[(int)Math.min(BLOCK,size-base)];
                // A paused stream can time out on the PC. Resume once with the same ETag.
                boolean reused=input!=null && base==next;
                if (!reused) reopen(base);
                try { input.readFully(data); }
                catch (IOException e) {
                    if (!reused || revoked()) throw e;
                    reopen(base);
                    input.readFully(data);
                }
                next=base+data.length;
                blocks.put(base,data);
                if (next==size) { input.close(); input=null; }
                return data;
            }

            private void reopen(long base) throws IOException {
                if (input!=null) input.close();
                input=null;
                input=new DataInputStream(request(false,null,base).body().byteStream());
            }

            @Override public synchronized int readAt(long position,byte[] buffer,int offset,int count) throws IOException {
                if (closed || revoked() || position<0) throw new IOException("Media closed.");
                if (count==0) return 0;
                if (position>=size) return -1;
                int length=(int)Math.min(count,size-position);
                for (int copied=0;copied<length;) {
                    int within=(int)(position%BLOCK);
                    byte[] data=block(position-within);
                    int n=Math.min(length-copied,data.length-within);
                    System.arraycopy(data,within,buffer,offset+copied,n);
                    copied+=n;
                    position+=n;
                }
                return length;
            }
            @Override public synchronized void close() throws IOException {
                closed=true;
                blocks.evictAll();
                if (input!=null) input.close();
            }
        };
    }
}
