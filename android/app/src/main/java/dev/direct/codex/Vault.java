package dev.direct.codex;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.util.*;
import org.json.JSONArray;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;
import org.json.JSONObject;

final class Vault {
    private static final String NAME = "direct.pc.v1";
    private final SharedPreferences prefs;
    private final Context app;
    Vault(Context context) {
        app=context.getApplicationContext();
        prefs=app.getSharedPreferences(NAME, Context.MODE_PRIVATE);
    }

    void observe(SharedPreferences.OnSharedPreferenceChangeListener listener,boolean on) {
        if (on) prefs.registerOnSharedPreferenceChangeListener(listener);
        else prefs.unregisterOnSharedPreferenceChangeListener(listener);
    }

    private SharedPreferences engines() {
        return app.getSharedPreferences("dictation",Context.MODE_PRIVATE);
    }

    Boolean chatGPTDictation(Pc host) {
        String key=Alerts.key(host);
        return engines().contains(key)?engines().getBoolean(key,false):null;
    }

    void setDictation(Pc host,boolean chatGPT) {
        engines().edit().putBoolean(Alerts.key(host),chatGPT).apply();
    }

    Pc fresh(String address) throws Exception { return bind(Pc.fresh(address)); }

    // A per-computer replacement hint. Never send the platform ID or use it as a credential.
    String phoneTag(byte[] cert) {
        try {
            String id=android.provider.Settings.Secure.getString(app.getContentResolver(),
                android.provider.Settings.Secure.ANDROID_ID);
            if(id==null || !id.matches("(?i)[0-9a-f]{1,16}") || id.matches("0+") ||
                id.equalsIgnoreCase("9774d56d682e549c")) return null;
            java.security.MessageDigest hash=java.security.MessageDigest.getInstance("SHA-256");
            hash.update(("CoDirex phone v1:"+app.getPackageName()+":"+id+":").getBytes(StandardCharsets.UTF_8));
            return Base64.getUrlEncoder().withoutPadding().encodeToString(hash.digest(cert));
        } catch(Exception unavailable) { return null; }
    }

    // Resolve once on the network worker. Some OEMs expose a product name separately.
    private static class MarketName {
        static final String header=read();

        private static String read() {
            Process process=null;
            try {
                process=new ProcessBuilder("/system/bin/getprop","ro.product.marketname").start();
                if(!process.waitFor(500,java.util.concurrent.TimeUnit.MILLISECONDS) || process.exitValue()!=0) return null;
                try(java.io.BufferedReader in=new java.io.BufferedReader(
                        new java.io.InputStreamReader(process.getInputStream(),StandardCharsets.UTF_8))) {
                    return Pc.marketHeader(android.os.Build.MODEL,in.readLine());
                }
            } catch(InterruptedException interrupted) {
                Thread.currentThread().interrupt();
            } catch(IOException | SecurityException unavailable) {
                // Keep the standard Android brand and model.
            } finally {
                if(process!=null) process.destroy();
            }
            return null;
        }
    }

    private Pc bind(Pc pc) {
        pc.phoneTag=this::phoneTag;
        pc.marketName=()->MarketName.header;
        pc.modelHeader=Pc.modelHeader(android.os.Build.BRAND,android.os.Build.MODEL);
        pc.onUnpaired=()->new android.os.Handler(app.getMainLooper()).post(()->revoke(pc));
        return pc;
    }

    // Run on the main thread alongside saves, including when Alerts reconnects.
    private void revoke(Pc rejected) {
        try { remove(rejected); }
        catch (Exception ignored) { /* A later authenticated rejection can retry. */ }
    }

    private void remove(Pc rejected) throws Exception {
        List<Pc> hosts=all();
        if (hosts.isEmpty()) return;
        boolean active=same(hosts.get(0),rejected);
        if (!hosts.removeIf(saved->same(saved,rejected))) return;
        write(hosts);
        String key=Alerts.key(rejected);
        engines().edit().remove(key).apply();
        for (SharedPreferences store:Arrays.asList(app.getSharedPreferences("viewed.v1",Context.MODE_PRIVATE),Alerts.latest(app),Alerts.prefs(app))) {
            SharedPreferences.Editor edits=store.edit();
            for (String name:store.getAll().keySet())
                if (Arrays.asList(name.split("/")).contains(key)) edits.remove(name);
            edits.apply();
        }
        if (active) {
            if (hosts.isEmpty()) Alerts.disconnect(app);
            else Alerts.switched(app);
        }
    }

    static boolean same(Pc a,Pc b) {
        return a!=null && b!=null && a.token.equals(b.token) && Arrays.equals(a.certificate(),b.certificate());
    }

    private SecretKey key() throws Exception {
        KeyStore store = KeyStore.getInstance("AndroidKeyStore");
        store.load(null);
        if (store.containsAlias(NAME)) return (SecretKey)store.getKey(NAME, null);
        KeyGenerator generator = KeyGenerator.getInstance("AES", "AndroidKeyStore");
        generator.init(new KeyGenParameterSpec.Builder(NAME, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build());
        return generator.generateKey();
    }

    void rename(Pc pc,String name) throws Exception {
        List<Pc> hosts=all();
        for(Pc saved:hosts) if(same(saved,pc)) {
            saved.nickname=name.trim();
            write(hosts);
            pc.nickname=saved.nickname;
            return;
        }
        throw new IOException("Computer no longer paired");
    }

    Pc updateAddress(Pc target,String address) throws Exception {
        List<Pc> hosts=all();
        int index=-1;
        for(int i=0;i<hosts.size();i++) {
            Pc saved=hosts.get(i);
            if(same(saved,target)) index=i;
            else if(saved.address.equals(address)) throw new Pc.Failure("Another computer already uses this address.");
        }
        if(index<0) throw new Pc.Failure("This computer is no longer paired.");
        Pc saved=hosts.get(index);
        Pc updated=bind(new Pc(address,saved.token,saved.certificate()));
        updated.tavern=saved.tavern;
        updated.nickname=saved.nickname;
        hosts.set(index,updated);
        write(hosts);
        return updated;
    }

    void save(Pc pc) throws Exception {
        List<Pc> hosts=all();
        pc.nickname=pc.tavern?"SillyTavern":"";
        for(Pc saved:hosts) if(same(pc,saved)) pc.nickname=saved.nickname;
        hosts.removeIf(saved->Arrays.equals(saved.certificate(),pc.certificate()));
        hosts.add(0,pc);
        write(hosts);
        if (pc.pairedAt>0) Alerts.recordPairing(app,pc);
        bind(pc);
        try {
            KeyStore store=KeyStore.getInstance("AndroidKeyStore");
            store.load(null);
            store.deleteEntry(alias(pc.certificate()));
        } catch (Exception ignored) { /* A stale proof cannot authorize a login. */ }
    }

    // Active record first. Older installations have just the top-level record.
    private JSONObject recordFor(Pc pc) throws Exception {
        return new JSONObject().put("tavern",pc.tavern).put("nickname",pc.nickname).put("address",pc.address).put("token",pc.token)
            .put("cert",Base64.getEncoder().encodeToString(pc.certificate()));
    }

    private void write(List<Pc> hosts) throws Exception {
        if (hosts.isEmpty()) {
            if (!prefs.edit().remove("iv").remove("data").commit()) throw new IOException();
            Drafts.retain(hosts);
            return;
        }
        Base64.Encoder enc=Base64.getEncoder();
        JSONObject data=recordFor(hosts.get(0));
        JSONArray others=new JSONArray();
        for (int i=1;i<hosts.size();i++) others.put(recordFor(hosts.get(i)));
        if (others.length()>0) data.put("others",others);
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE, key());
        byte[] encrypted = cipher.doFinal(data.toString().getBytes(StandardCharsets.UTF_8));
        if (!prefs.edit().putString("iv", enc.encodeToString(cipher.getIV()))
            .putString("data", enc.encodeToString(encrypted)).commit()) throw new IOException();
        Drafts.retain(hosts);
    }

    Pc load() throws Exception {
        JSONObject data=read();
        return data==null?null:decode(data);
    }

    List<Pc> all() throws Exception {
        List<Pc> result=new ArrayList<>();
        JSONObject data=read();
        if (data!=null) {
            result.add(decode(data));
            JSONArray others=data.optJSONArray("others");
            if (others!=null) for(int i=0;i<others.length();i++) result.add(decode(others.getJSONObject(i)));
        }
        return result;
    }

    private Pc decode(JSONObject data) throws Exception {
        Pc pc=new Pc(data.getString("address"),data.getString("token"),Base64.getDecoder().decode(data.getString("cert")));
        pc.tavern=data.optBoolean("tavern");
        pc.nickname=data.optString("nickname","");
        return bind(pc);
    }

    private JSONObject read() throws Exception {
        if (!prefs.contains("data")) return null;
        Base64.Decoder dec = Base64.getDecoder();
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.DECRYPT_MODE, key(),
            new GCMParameterSpec(128, dec.decode(prefs.getString("iv",""))));
        return new JSONObject(new String(cipher.doFinal(dec.decode(prefs.getString("data",""))),
            StandardCharsets.UTF_8));
    }

    private static String alias(byte[] cert) throws Exception {
        byte[] id=java.security.MessageDigest.getInstance("SHA-256").digest(cert);
        return NAME+".replace."+Base64.getUrlEncoder().withoutPadding().encodeToString(id);
    }

    SecretKey replacementKey(byte[] cert) {
        try {
            for(Pc saved:all()) if(Arrays.equals(cert,saved.certificate())) return saved.replacementKey();
        } catch(Exception unavailable) { /* Try the key retained by Forget. */ }
        try {
            KeyStore store=KeyStore.getInstance("AndroidKeyStore");
            store.load(null);
            return (SecretKey)store.getKey(alias(cert),null);
        } catch (Exception unavailable) { return null; }
    }

    void forget(Pc pc) throws Exception {
        try {
            // Import only the one-way digest, scoped to this PC and usable for signing only.
            KeyStore store=KeyStore.getInstance("AndroidKeyStore");
            store.load(null);
            store.setEntry(alias(pc.certificate()),new KeyStore.SecretKeyEntry(pc.replacementKey()),
                new android.security.keystore.KeyProtection.Builder(KeyProperties.PURPOSE_SIGN)
                    .setDigests(KeyProperties.DIGEST_SHA256).build());
        } catch (Exception unavailable) {
            // Forget must still remove the login even if the device cannot retain proof.
        } finally {
            remove(pc);
        }
    }
}
