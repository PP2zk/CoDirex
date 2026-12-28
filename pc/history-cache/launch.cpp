// Start only the installed stdio app-server with our sibling history cache.
#include <windows.h>
#include <detours.h>
#include <string>

int wmain(int argc, wchar_t **argv) {
  int command = 2;
  while (command + 1 < argc &&
         (!wcscmp(argv[command], L"-c") || !wcscmp(argv[command], L"--config")))
    command += 2;
  if (command >= argc || wcscmp(argv[command], L"app-server"))
    return 2;
  std::wstring exe(argv[1]);
  if (exe.size() < 12 ||
      _wcsicmp(exe.c_str() + exe.size() - 10, L"\\codex.exe"))
    return 2;
  char path[MAX_PATH]{};
  auto size = GetModuleFileNameA(nullptr, path, MAX_PATH);
  if (!size || size >= MAX_PATH || !strrchr(path, '\\'))
    return 2;
  std::string dll = std::string(path, strrchr(path, '\\') + 1) + "history.dll";
  // Go supplies a quoted wrapper followed by the original escaped command.
  auto line = GetCommandLineW();
  auto end = *line == '"' ? wcschr(line + 1, '"') : wcschr(line, ' ');
  if (!end)
    return 2;
  if (*end == '"')
    ++end;
  while (*end == ' ')
    ++end;
  std::wstring args(end);
  STARTUPINFOW si{sizeof(si)};
  si.dwFlags = STARTF_USESTDHANDLES;
  si.hStdInput = GetStdHandle(STD_INPUT_HANDLE);
  si.hStdOutput = GetStdHandle(STD_OUTPUT_HANDLE);
  si.hStdError = GetStdHandle(STD_ERROR_HANDLE);
  PROCESS_INFORMATION pi{};
  if (!DetourCreateProcessWithDllExW(exe.c_str(), args.data(), nullptr, nullptr,
                                     TRUE, 0, nullptr, nullptr, &si, &pi,
                                     dll.c_str(), nullptr)) {
    // No input consumed. Preserve native operation when instrumentation is
    // unavailable.
    fwprintf(stderr, L"CoDirex history cache unavailable (%lu)\n",
             GetLastError());
    args = end;
    if (!CreateProcessW(exe.c_str(), args.data(), nullptr, nullptr, TRUE, 0,
                        nullptr, nullptr, &si, &pi))
      return 3;
  }
  CloseHandle(pi.hThread);
  WaitForSingleObject(pi.hProcess, INFINITE);
  DWORD code = 1;
  GetExitCodeProcess(pi.hProcess, &code);
  CloseHandle(pi.hProcess);
  return code;
}
