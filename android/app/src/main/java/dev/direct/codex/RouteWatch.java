package dev.direct.codex;

import android.content.Context;
import android.net.*;
import android.os.Handler;
import android.os.SystemClock;
import java.util.Objects;

/** Main-thread observer only. Keep Android's VPN routing for every socket. */
final class RouteWatch {
    private final ConnectivityManager manager;
    private final Handler main;
    private final Runnable refresh;
    private boolean closed;
    private Network active;
    private int transports=-1;
    private final long started=SystemClock.elapsedRealtime();

    private void changed() {
        if (closed) return;
        main.removeCallbacks(refresh);
        main.postDelayed(refresh,450);
    }

    private final ConnectivityManager.NetworkCallback route=new ConnectivityManager.NetworkCallback() {
        @Override public void onAvailable(Network network) {
            if (!Objects.equals(active,network)) {
                active=network;
                transports=-1;
                changed();
            }
        }
        @Override public void onLost(Network network) {
            if (network.equals(active)) {
                active=null;
                transports=-1;
                changed();
            }
        }
        @Override public void onCapabilitiesChanged(Network network,NetworkCapabilities c) {
            if (!network.equals(active)) return;
            int next=(c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)?1:0)
                    |(c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)?2:0)
                    |(c.hasTransport(NetworkCapabilities.TRANSPORT_VPN)?4:0);
            if (transports!=-1 && transports!=next) changed();
            transports=next;
        }
    };

    // A VPN can retain both its network ID and transport flags across a handoff.
    private final ConnectivityManager.NetworkCallback physical=new ConnectivityManager.NetworkCallback() {
        @Override public void onLost(Network network) { changed(); }
        @Override public void onAvailable(Network network) {
            // Registration also replays all currently available networks.
            if (SystemClock.elapsedRealtime()-started>500) changed();
        }
    };

    RouteWatch(Context context,Handler main,Runnable refresh) {
        this.main=main;
        this.refresh=refresh;
        manager=context.getSystemService(ConnectivityManager.class);
        try {
            active=manager.getActiveNetwork();
            manager.registerDefaultNetworkCallback(route,main);
            manager.registerNetworkCallback(new NetworkRequest.Builder()
                .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                .addTransportType(NetworkCapabilities.TRANSPORT_CELLULAR).build(),physical,main);
        } catch (RuntimeException unavailable) {
            // Socket failures and timed retries still work on restricted devices.
            android.util.Log.w("CoDirex","Network monitoring limited",unavailable);
        }
    }

    void close() {
        closed=true;
        main.removeCallbacks(refresh);
        for (ConnectivityManager.NetworkCallback callback:new ConnectivityManager.NetworkCallback[]{route,physical}) {
            try { manager.unregisterNetworkCallback(callback); }
            catch (RuntimeException ignored) { /* Registration may have failed. */ }
        }
    }
}
