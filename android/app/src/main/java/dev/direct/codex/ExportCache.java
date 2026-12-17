package dev.direct.codex;

import android.os.SystemClock;
import java.io.*;
import java.util.*;
import java.util.concurrent.*;

/** One directory per temporary export. Writers, chooser handoffs and readers hold independent leases. */
final class ExportCache {
    static final long LIMIT=512L*1024*1024, HOUR=3600000L;
    static final ExecutorService worker=Executors.newSingleThreadExecutor();
    private static final Map<File,Integer> active=new HashMap<>();
    private static long lastCheck=-1;

    static synchronized File begin(File cache,String name,long size) throws IOException {
        trim(cache,false);
        File dir=new File(cache,"exports/"+UUID.randomUUID());
        if (size>cache.getUsableSpace() || !dir.mkdirs()) throw new IOException("Not enough space for a local copy.");
        File file=new File(dir,name);
        retain(file);
        return file;
    }

    static synchronized void retain(File file) {
        active.merge(file.getParentFile(),1,Integer::sum);
    }

    static synchronized void release(File file) {
        File dir=file.getParentFile();
        active.computeIfPresent(dir,(key,n)->n==1?null:n-1);
        if (!active.containsKey(dir)) trim(dir.getParentFile().getParentFile(),false);
    }

    static synchronized void discard(File file) {
        file.delete();
        file.getParentFile().delete();
        release(file);
    }

    static synchronized void foreground(File cache,boolean created) {
        long now=SystemClock.elapsedRealtime();
        if (created || due(now,lastCheck)) trim(cache,false);
    }

    static boolean due(long now,long last) { return last<0 || now-last>=HOUR; }

    static synchronized long size(File cache) { return scan(cache,false,false); }

    static synchronized long trim(File cache,boolean clear) {
        lastCheck=SystemClock.elapsedRealtime();
        return scan(cache,true,clear);
    }

    private static long scan(File cache,boolean clean,boolean clear) {
        File[] dirs=new File(cache,"exports").listFiles();
        if (dirs==null) return 0;
        long cutoff=System.currentTimeMillis()-24*HOUR;
        long total=0;
        List<File> idle=new ArrayList<>();
        for (File dir:dirs) {
            File[] files=dir.listFiles();
            if (files==null) continue;
            boolean free=clean && !active.containsKey(dir);
            for (File f:files) {
                if (!f.isFile()) continue;
                total+=f.length();
                if (free) idle.add(f);
            }
            if (free && files.length==0) dir.delete();
        }
        // Directory timestamps represent creation. Opening or reading a copy never renews its TTL.
        idle.sort(Comparator.comparingLong(f->f.getParentFile().lastModified()));
        for (File f:idle) {
            File dir=f.getParentFile();
            if (!clear && total<=LIMIT && dir.lastModified()>cutoff) break;
            long bytes=f.length();
            if (f.delete()) {
                total-=bytes;
                dir.delete();
            }
        }
        return total;
    }
}
