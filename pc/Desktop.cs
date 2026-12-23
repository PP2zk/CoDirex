using System.IO;
using System.Reflection;

[assembly: AssemblyProduct("CoDirex")]
[assembly: AssemblyFileVersion("0.3.15.0")]
[assembly: AssemblyInformationalVersion("0.3.15")]

internal static class Desktop {
    internal static string Resource(string name) {
        using (var reader = new StreamReader(Assembly.GetExecutingAssembly().GetManifestResourceStream(name)))
            return reader.ReadToEnd();
    }
}
