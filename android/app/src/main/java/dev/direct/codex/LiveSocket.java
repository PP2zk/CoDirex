package dev.direct.codex;

import java.util.concurrent.TimeUnit;
import java.util.function.Consumer;
import java.util.function.BiConsumer;
import okhttp3.*;
import org.json.JSONObject;

/** One ordered stream per visible screen, independent of the notification service. */
final class LiveSocket extends WebSocketListener {
    static OkHttpClient client(Pc pc) {
        return new OkHttpClient.Builder()
                .proxy(java.net.Proxy.NO_PROXY)
                .followRedirects(false).followSslRedirects(false)
                .connectTimeout(5,TimeUnit.SECONDS)
                .pingInterval(30,TimeUnit.SECONDS)
                .sslSocketFactory(pc.sockets,pc.trust)
                .hostnameVerifier((name,session)->{
                    try {
                        return name.equals(pc.address.split(":")[0]) &&
                            java.security.MessageDigest.isEqual(pc.certificate(),session.getPeerCertificates()[0].getEncoded());
                    } catch(Exception e) { return false; }
                }).build();
    }

    // Large uploads use raw bytes so neither side holds a base64 copy.
    static void upload(Pc pc,JSONObject part,java.io.InputStream in,long size,boolean chunks) throws Exception {
        String id=java.util.UUID.randomUUID().toString();
        var digest=java.security.MessageDigest.getInstance("SHA-256");
        OkHttpClient http=client(pc).newBuilder().retryOnConnectionFailure(false)
            .callTimeout(120,TimeUnit.SECONDS).writeTimeout(60,TimeUnit.SECONDS).build();
        try {
            for(long offset=0;offset<size;) {
                long length=chunks?Math.min(4L<<20,size-offset):size;
                RequestBody body=new RequestBody() {
                    @Override public boolean isOneShot(){return true;}
                    @Override public MediaType contentType(){return MediaType.get("application/octet-stream");}
                    @Override public long contentLength(){return length;}
                    @Override public void writeTo(okio.BufferedSink out) throws java.io.IOException {
                        byte[] block=new byte[65536];
                        for(long left=length;left>0;) {
                            int n=in.read(block,0,(int)Math.min(block.length,left));
                            if(n<=0) throw new java.io.EOFException();
                            digest.update(block,0,n);
                            out.write(block,0,n);
                            left-=n;
                        }
                    }
                };
                Request request=new Request.Builder().url("https://"+pc.address+"/upload")
                    .header("Authorization","Bearer "+pc.token).header("X-Upload-ID",id)
                    .header("X-Upload-Offset",Long.toString(offset)).header("X-Upload-Size",Long.toString(size))
                    .header("X-Upload-Mode",chunks?"chunks":"direct").post(body).build();
                try(Response response=http.newCall(request).execute()) {
                    checkPairing(pc,response);
                    if(response.code()==400 || response.code()==404) throw new Pc.Failure("Update CoDirex on your computer to upload large files.");
                    if(response.body()==null || response.body().source().request(65536)) throw new java.io.IOException();
                    JSONObject reply=Pc.checked(response.code(),new JSONObject(response.body().string()),false);
                    offset+=length;
                    if(reply.optLong("offset")!=offset) throw new java.io.IOException();
                }
            }
            if(in.read()!=-1) throw new Pc.Failure("File changed. Select it again.");
            StringBuilder hash=new StringBuilder();
            for(byte b:digest.digest()) hash.append(Integer.toHexString((b&255)+256).substring(1));
            part.put("uploadId",id).put("checksum",hash.toString());
        } catch(Pc.Failure e) {throw e;}
        catch(java.io.IOException e) {throw new Pc.Failure("Upload interrupted. Message not sent. Check the connection and try again.");}
    }

    static final long EDIT_TIMEOUT=TimeUnit.SECONDS.toNanos(20);

    // One deadline covers connecting, writing and reading. Never replay an edit.
    static void submitEdit(Pc pc,JSONObject payload,long deadlineNanos) throws Exception {
        if (!pc.hasCertificate()) throw new Pc.EditRejected("Pair with your computer first.");
        OkHttpClient http=client(pc).newBuilder().retryOnConnectionFailure(false)
            .connectTimeout(4500,TimeUnit.MILLISECONDS).readTimeout(0,TimeUnit.MILLISECONDS).build();
        RequestBody body=new RequestBody() {
            final byte[] bytes=payload.toString().getBytes(java.nio.charset.StandardCharsets.UTF_8);
            @Override public boolean isOneShot() { return true; }
            @Override public MediaType contentType() { return MediaType.get("application/json; charset=utf-8"); }
            @Override public long contentLength() { return bytes.length; }
            @Override public void writeTo(okio.BufferedSink out) throws java.io.IOException { out.write(bytes); }
        };
        Request request=new Request.Builder().url("https://"+pc.address+"/action")
            .header("Authorization","Bearer "+pc.token).post(body).build();
        Call call=http.newCall(request);
        long remaining=deadlineNanos-System.nanoTime();
        if (remaining<=0) throw new Pc.EditRejected("Timed out before sending the edit.");
        call.timeout().timeout(remaining,TimeUnit.NANOSECONDS);
        try {
            editResponse(pc,call,true);
        } catch (Pc.EditRejected rejected) {
            throw rejected;
        } catch (Exception uncertain) {
            // An older companion may return before the edit finishes. Only
            // query this receipt, using what remains of the original deadline.
            try {
                JSONObject query=new JSONObject().put("id",payload.getString("id"))
                    .put("requestId",payload.getString("requestId"));
                Request status=request.newBuilder().url("https://"+pc.address+"/edit/status")
                    .post(RequestBody.create(query.toString(),MediaType.get("application/json"))).build();
                Call check=http.newCall(status);
                long left=deadlineNanos-System.nanoTime();
                if (left>0) {
                    check.timeout().timeout(left,TimeUnit.NANOSECONDS);
                    if (editResponse(pc,check,false).optBoolean("confirmed")) return;
                }
            } catch (Exception ignored) { /* An unavailable receipt cannot prove rejection. */ }
            throw new Pc.Failure("Unable to confirm this edit.");
        }
    }

    private static JSONObject editResponse(Pc pc,Call call,boolean requireOk) throws Exception {
        try(Response response=call.execute()) {
            checkPairing(pc,response);
            ResponseBody reply=response.body();
            if(reply==null || reply.source().request(128*1024L))
                throw new Pc.Failure("Unexpected edit response.");
            return Pc.checked(response.code(),new JSONObject(reply.string()),requireOk);
        }
    }

    static void checkPairing(Pc pc,Response response) {
        if (response!=null) pc.checkPairing(response.code(),response.header(Pc.PAIRING_HEADER));
    }

    private final Pc pc;
    private final String id, subscription;
    private final Consumer<JSONObject> pages;
    private final BiConsumer<Exception,Boolean> failure;
    private final WebSocket socket;
    private JSONObject latest;

    LiveSocket(Pc pc,String id,String search,Consumer<JSONObject> pages,
               BiConsumer<Exception,Boolean> failure) {
        this.pc=pc;
        this.id=id;
        this.pages=pages;
        this.failure=failure;
        subscription="{\"watchArchive\":true,\"id\":"+JSONObject.quote(id)+",\"search\":"+JSONObject.quote(search)+"}";
        Request request=new Request.Builder().url("wss://"+pc.address+"/live")
            .header(Pc.PHONE_READS,"1")
            .header("Authorization","Bearer "+pc.token).build();
        socket=client(pc).newWebSocket(request,this);
    }

    void stop() { socket.cancel(); }

    @Override public void onOpen(WebSocket ws,Response response) { ws.send(subscription); }

    @Override public void onMessage(WebSocket ws,String text) {
        try {
            JSONObject frame=new JSONObject(text);
            if (frame.has("error")) throw new Pc.Failure(frame.getString("error"));
            // Never use a tail-only snapshot as the base for streaming or paging.
            if (frame.optBoolean("previewOnly")) return;
            if (id.isEmpty()) frame.getJSONArray("data");
            else if (frame.has("partial")) {
                frame=TurnPager.partial(latest,frame);
                if (frame==null) return;
            } else {
                if (!id.equals(frame.getString("id"))) throw new Pc.Failure("Different chat returned.");
                frame.getJSONArray("messages");
            }
            latest=frame;
            pages.accept(frame);
        } catch(Exception ex) {
            failure.accept(ex,false);
            ws.cancel();
        }
    }

    @Override public void onFailure(WebSocket ws,Throwable cause,Response response) {
        checkPairing(pc,response);
        failure.accept(cause instanceof Exception ? (Exception)cause : new java.io.IOException(cause),
            response!=null && (response.code()==404 || response.code()==405));
    }

    @Override public void onClosing(WebSocket ws,int code,String reason) {
        pc.socketClosing(code,reason);
        ws.close(1000,null);
        failure.accept(new java.io.IOException("Disconnected"),false);
    }
}
