package dev.direct.codex;

import java.io.*;
import java.net.*;

import java.nio.charset.StandardCharsets;
import java.security.*;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.Base64;
import java.util.Locale;
import javax.net.ssl.*;
import org.json.JSONObject;

/** A new pairing attempt has its own ephemeral token and TLS context. */
final class Pc {
    static final String DEFAULT_PORT = "8731";
    final String address, token;
    private volatile byte[] der;
    final SSLSocketFactory sockets;
    final X509TrustManager trust;

    static class Failure extends IOException {
        Failure(String message) { super(message); }
    }

    static final class EditRejected extends Failure {
        EditRejected(String message) { super(message); }
    }

    static final class SendUnconfirmed extends Failure {
        SendUnconfirmed(Exception cause) {
            super("Send not confirmed.");
            initCause(cause);
        }
    }

    static String normalize(String address) throws Failure {
        String[] fields = address.split(":", 2);
        return endpoint(fields[0], fields.length == 2 ? fields[1] : DEFAULT_PORT);
    }

    static String endpoint(String ip, String port) throws Failure {
        ip = ip.trim();
        port = port.trim();
        Failure invalid = new Failure("Enter a valid IPv4 address.");
        String[] numbers = ip.split("\\.", -1);
        if (numbers.length != 4) throw invalid;
        for (String n : numbers) {
            if (!n.matches("0|[1-9][0-9]{0,2}") || Integer.parseInt(n) > 255) throw invalid;
        }
        if (!port.matches("[1-9][0-9]{0,4}") || Integer.parseInt(port) > 65535)
            throw new Failure("Enter a port from 1 to 65535.");
        return ip + ":" + port;
    }

    boolean tavern;
    String nickname="";
    String displayName() {return nickname.isEmpty()?address:nickname;}

    static Pc fresh(String address) throws Exception {
        byte[] key = new byte[32];
        new SecureRandom().nextBytes(key);
        return new Pc(address, Base64.getUrlEncoder().withoutPadding().encodeToString(key), null);
    }

    Pc(String address, String token, byte[] pin) throws Exception {
        this.address = normalize(address);
        this.token = token;
        der = pin;
        SSLContext context = SSLContext.getInstance("TLS");
        trust = new X509TrustManager() {
            public X509Certificate[] getAcceptedIssuers() { return new X509Certificate[0]; }
            public void checkClientTrusted(X509Certificate[] chain, String type) throws CertificateException {
                throw new CertificateException();
            }
            public void checkServerTrusted(X509Certificate[] chain, String type) throws CertificateException {
                if (chain == null || chain.length == 0) throw new CertificateException();
                chain[0].checkValidity();
                byte[] presented = chain[0].getEncoded();
                synchronized (Pc.this) {
                    if (der == null) der = presented;
                    if (!MessageDigest.isEqual(der, presented)) throw new CertificateException("Certificate changed");
                }
            }
        };
        context.init(null, new TrustManager[]{trust}, null);
        sockets = context.getSocketFactory();
    }

    boolean hasCertificate() { return der != null; }
    byte[] certificate() { return der.clone(); }

    static String originalHash(String source) throws NoSuchAlgorithmException {
        byte[] hash=MessageDigest.getInstance("SHA-256").digest(source.getBytes(StandardCharsets.UTF_8));
        return String.format(Locale.ROOT,"%064x",new java.math.BigInteger(1,hash));
    }

    private volatile String challenge;
    private volatile boolean cancelled;

    private byte[] pairHash(String nonce) throws Exception {
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        digest.update("CoDirex PIN v1:".getBytes(StandardCharsets.US_ASCII));
        if (nonce != null) digest.update(der);
        digest.update(token.getBytes(StandardCharsets.US_ASCII));
        if (nonce != null) digest.update(nonce.getBytes(StandardCharsets.US_ASCII));
        return digest.digest();
    }

    String code() throws Exception {
        long value = java.nio.ByteBuffer.wrap(pairHash(challenge)).getInt() & 0xffffffffL;
        return String.format(Locale.US, "%06d", value % 1000000);
    }

    private JSONObject commitment() throws Exception {
        return new JSONObject().put("commitment", Base64.getUrlEncoder().withoutPadding().encodeToString(pairHash(null)));
    }

    // This key can prove continuity but cannot authenticate API calls.
    javax.crypto.SecretKey replacementKey() throws GeneralSecurityException {
        byte[] hash=MessageDigest.getInstance("SHA-256").digest(token.getBytes(StandardCharsets.US_ASCII));
        return new javax.crypto.spec.SecretKeySpec(hash,"HmacSHA256");
    }

    interface PreviousPairing {
        javax.crypto.SecretKey lookup(byte[] certificate);
    }

    java.util.function.Function<byte[],String> phoneTag;
    private volatile String cachedTag;
    String modelHeader;
    java.util.function.Supplier<String> marketName;

    static String marketHeader(String model,String name) {
        if(name==null || name.trim().equalsIgnoreCase(model) || name.trim().length()>80) return null;
        return modelHeader(null,name);
    }

    static String modelHeader(String brand,String model) {
        model=model==null?"":model.trim();
        brand=brand==null?"":brand.trim();
        if(model.isEmpty() || "unknown".equalsIgnoreCase(model)) return null;
        if(!brand.isEmpty() && !"unknown".equalsIgnoreCase(brand) &&
                !model.regionMatches(true,0,brand,0,brand.length())) {
            model=Character.toUpperCase(brand.charAt(0))+brand.substring(1)+" "+model;
        }
        return Base64.getUrlEncoder().withoutPadding().encodeToString(model.getBytes(StandardCharsets.UTF_8));
    }
    private String replacementProof;

    long pairedAt;
    boolean pair() throws Exception { return pair(null); }

    boolean pair(PreviousPairing previous) throws Exception {
        if (challenge == null) {
            JSONObject response=post("/pair", commitment());
            String nonce=response.optString("challenge");
            if (!nonce.matches("[A-Za-z0-9_-]{43}")) throw new Failure("Update CoDirex on your computer.");
            if (previous!=null && response.optBoolean("canReplace")) {
                javax.crypto.SecretKey key=previous.lookup(certificate());
                if (key!=null) {
                    javax.crypto.Mac mac=javax.crypto.Mac.getInstance("HmacSHA256");
                    mac.init(key);
                    mac.update("CoDirex replace v1:".getBytes(StandardCharsets.US_ASCII));
                    mac.update(der);
                    mac.update(token.getBytes(StandardCharsets.US_ASCII));
                    replacementProof=Base64.getUrlEncoder().withoutPadding()
                        .encodeToString(mac.doFinal(nonce.getBytes(StandardCharsets.US_ASCII)));
                }
            }
            challenge = nonce;
        }
        JSONObject request = commitment().put("challenge", challenge).put("token", token);
        if (cancelled) request.put("cancel", true);
        else if (replacementProof!=null) request.put("replacementProof", replacementProof);
        JSONObject response=post("/pair",request);
        tavern=response.optBoolean("tavern");
        return response.optBoolean("ok") && !cancelled;
    }

    void cancelPairing() {
        cancelled = true;
        try { if (challenge != null) pair(); } catch (Exception ignored) { /* The computer also expires the request. */ }
    }

    static final String PAIRING_HEADER="X-CoDirex-Pairing";
    volatile Runnable onUnpaired;

    void checkPairing(int status,String state) {
        Runnable callback=onUnpaired;
        if (status==401 && "unpaired".equals(state) && callback!=null) callback.run();
    }

    void socketClosing(int code,String reason) {
        Runnable callback=onUnpaired;
        if (code==4001 && "unpaired".equals(reason) && callback!=null) callback.run();
    }

    private volatile boolean legacyChat;

    JSONObject chat(JSONObject request) throws Exception {
        if (!legacyChat) {
            try { return post("/chat/slice", request); }
            catch (MissingEndpoint e) { legacyChat=true; }
        }
        return post("/chat", request);
    }

    private static final class MissingEndpoint extends Failure {
        MissingEndpoint() { super("Update CoDirex on your computer."); }
    }

    static final String PHONE_READS="X-CoDirex-Phone-Reads";
    JSONObject post(String path, JSONObject request) throws Exception {
        boolean pairing = path.equals("/pair");
        if (!pairing && der == null) throw new Failure("Pair with your computer first.");
        URL url = new URL("https://" + address + path);
        HttpsURLConnection conn = (HttpsURLConnection) url.openConnection(Proxy.NO_PROXY);
        boolean uncertain=false;
        try {
            conn.setSSLSocketFactory(sockets);
            // The full certificate is the identity, independent of LAN address changes.
            conn.setHostnameVerifier((host, session) -> {
                try {
                    return host.equals(url.getHost()) && der != null &&
                        MessageDigest.isEqual(der, session.getPeerCertificates()[0].getEncoded());
                } catch (Exception e) { return false; }
            });
            conn.setConnectTimeout(4500);
            conn.setReadTimeout((path.equals("/dictate") || path.equals("/dictate/chatgpt")) ? 60000 : path.equals("/thumbnail") ? 35000 : path.equals("/chat/slice") ? (request.has("cursor") ? 65000 : 35000)
                : path.equals("/action") || (path.equals("/session") && "create".equals(request.optString("action"))) ? 30000 : 15000);
            conn.setInstanceFollowRedirects(false);
            conn.setUseCaches(false);
            conn.setRequestMethod("POST");
            if (path.equals("/threads")) conn.setRequestProperty(PHONE_READS,"1");
            conn.setDoOutput(true);
            conn.setRequestProperty("Content-Type", "application/json; charset=utf-8");
            if (der!=null && phoneTag!=null && (pairing || path.equals("/threads") || path.equals("/chat/slice"))) {
                String market=marketName==null?null:marketName.get();
                String label=market==null?modelHeader:market;
                if(label!=null) conn.setRequestProperty("X-CoDirex-Model",label);
                if(market!=null && modelHeader!=null && !market.equals(modelHeader))
                    conn.setRequestProperty("X-CoDirex-Model-Code",modelHeader);
                if(cachedTag==null) cachedTag=phoneTag.apply(certificate());
                if(cachedTag!=null) conn.setRequestProperty("X-CoDirex-Phone",cachedTag);
            }
            if (!pairing) conn.setRequestProperty("Authorization", "Bearer " + token);
            byte[] bytes = request.toString().getBytes(StandardCharsets.UTF_8);
            conn.setFixedLengthStreamingMode(bytes.length);
            try (OutputStream out = conn.getOutputStream()) {
                uncertain=path.equals("/action") && "send".equals(request.optString("action"));
                out.write(bytes);
            }
            int status = conn.getResponseCode();
            if (!pairing) checkPairing(status,conn.getHeaderField(PAIRING_HEADER));
            if (status==404 && path.equals("/chat/slice")) throw new MissingEndpoint();
            if (status >= 300 && status < 400) throw new Failure("The address redirected. Check your computer's IP.");
            InputStream input = status >= 400 ? conn.getErrorStream() : conn.getInputStream();
            if (input == null) throw new Failure("Computer returned HTTP " + status);
            ByteArrayOutputStream buffer = new ByteArrayOutputStream();
            try (InputStream in = input) {
                byte[] chunk = new byte[16384];
                int n;
                while ((n = in.read(chunk)) != -1) {
                    if (buffer.size() + n > 12 * 1024 * 1024) throw new Failure("This response is too large.");
                    buffer.write(chunk, 0, n);
                }
            }
            JSONObject result = new JSONObject(buffer.toString("UTF-8"));
            // The companion also returns 409 when the desktop RPC times out.
            if (uncertain && status>=400 && status<500 && status!=408 && result.has("error")
                    && !"Desktop did not respond. Check the chat before retrying.".equals(result.optString("error")))
                uncertain=false;
            if (pairing && status == 202 && result.optBoolean("pending")) return result;
            checked(status,result,pairing || path.equals("/action") || path.equals("/answer"));
            if (pairing && request.has("token") && !cancelled) {
                long date=conn.getDate();
                pairedAt=(date>0 ? date : System.currentTimeMillis())/1000L;
            }
            return result;
        } catch (Exception e) {
            if (uncertain) throw new SendUnconfirmed(e);
            throw e;
        } finally { conn.disconnect(); }
    }

    static JSONObject checked(int status,JSONObject result,boolean requireOk) throws Failure {
        if (status == 409 && result.optBoolean("editRejected"))
            throw new EditRejected(result.optString("error","Desktop rejected the edit."));
        if (status != 200) throw new Failure(result.optString("error", "Computer returned HTTP " + status));
        if (requireOk && !result.optBoolean("ok")) throw new Failure("Unexpected reply.");
        return result;
    }
}
