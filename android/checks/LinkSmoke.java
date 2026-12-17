package dev.direct.codex;

import java.util.ArrayList;
import java.util.Arrays;

public final class LinkSmoke {
    private static void expect(String message,String... expected) {
        ArrayList<String> hits=new ArrayList<>();
        LinkTargets.scan(message,(start,end,target)-> {
            if (!target.equals(message.substring(start,end))) throw new AssertionError("Span mismatch");
            hits.add(target);
        });
        if (!hits.equals(Arrays.asList(expected))) throw new AssertionError(message+" => "+hits);
    }

    public static void main(String[] args) {
        expect("Open https://example.org/wiki/X_(Y)?k=1#anchor.", "https://example.org/wiki/X_(Y)?k=1#anchor");
        expect("Read (https://example.org), then https://example.net/a/b", "https://example.org","https://example.net/a/b");
        expect("路径：C:\\My Docs\\工作 (1).html。", "C:\\My Docs\\工作 (1).html");
        expect("Report /C:/My Folder/summary.md and details", "/C:/My Folder/summary.md");
        expect("See [generated](D:/My Files/file.txt#L42) for output", "D:/My Files/file.txt#L42");
        expect("D:/main.java:125:3 C:/other.js#L9-L12", "D:/main.java:125:3","C:/other.js#L9-L12");
        expect("file:///C:/Docs/My%20File.html", "file:///C:/Docs/My%20File.html");
        expect("“C:\\path.with spaces\\my file.txt”", "C:\\path.with spaces\\my file.txt");
        expect("C:/v1.2 results/report final.png", "C:/v1.2 results/report final.png");
        expect("Open C:\\v1.2 results\\My Docs\\README now", "C:\\v1.2 results\\My Docs\\README");
        expect("C:/My Docs/README", "C:/My Docs/README");
        expect("C:/My Docs/a.png / D:/b.txt", "C:/My Docs/a.png", "D:/b.txt");
        expect("C:/My Docs/a.png (D:/b.txt)", "C:/My Docs/a.png", "D:/b.txt");
        expect("C:/My Docs/a.png and D:/My Files/b.png", "C:/My Docs/a.png", "D:/My Files/b.png");
        expect("C:/My Docs/a.png   https://example.org/b", "C:/My Docs/a.png", "https://example.org/b");
        expect("javascript:alert(1) ftp://example.org mailto:x@example.org");
        for (String bad:new String[]{"javascript:alert(1)","data:text/html,hi","intent://x","//evil","content://provider","https://"," https://example.org","file:\n/foo"})
            if (LinkTargets.supported(bad)) throw new AssertionError(bad);
        for (String good:new String[]{"README.md","../src/main.cpp:20","/C:/My Docs/foo.txt","file:///C:/test.txt"})
            if (!LinkTargets.supported(good)) throw new AssertionError(good);
        System.out.println("Reply link checks passed");
    }
}
