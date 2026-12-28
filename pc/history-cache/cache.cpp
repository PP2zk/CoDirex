// CoDirex app-server history listings, Windows x64. No file open/write
// interception.
#include <cwchar>
#include <windows.h>
#include <detours.h>
#include <fstream>
#include <memory>
#include <mutex>
#include <string>
#include <unordered_map>
#include <unordered_set>
#include <vector>

using namespace std;
using Listing = vector<WIN32_FIND_DATAW>;
struct Snapshot {
  shared_ptr<Listing> rows;
  bool complete = false;
};
struct Cursor {
  shared_ptr<Snapshot> list;
  size_t pos;
  bool cached;
};
static auto first = FindFirstFileExW;
static auto nextfile = FindNextFileW;
static auto closefile = FindClose;
static wchar_t root[MAX_PATH];
static bool cache = false;
static wchar_t plan[MAX_PATH], gateName[128];
struct Store {
  mutex mu;
  unordered_map<wstring, shared_ptr<Snapshot>> dirs;
  unordered_map<HANDLE, Cursor> cursors;
  HANDLE watches[2];
  bool valid = true;
  unordered_set<wstring> omitted;
  bool narrow = false;
  HANDLE gate = nullptr;
  Store() {
    if (*plan && *gateName) {
      gate = OpenEventW(SYNCHRONIZE, FALSE, gateName);
      ifstream in(plan);
      string line;
      while (getline(in, line))
        omitted.emplace(line.begin(), line.end());
    }
    int n = 0;
    for (auto sub : {L"\\sessions", L"\\archived_sessions"}) {
      HANDLE h = FindFirstChangeNotificationW(
          (wstring(root) + sub).c_str(), TRUE,
          FILE_NOTIFY_CHANGE_FILE_NAME | FILE_NOTIFY_CHANGE_DIR_NAME |
              FILE_NOTIFY_CHANGE_ATTRIBUTES | FILE_NOTIFY_CHANGE_SIZE |
              FILE_NOTIFY_CHANGE_LAST_WRITE);
      if (h == INVALID_HANDLE_VALUE)
        valid = false;
      watches[n++] = h;
    }
  }
  void poll() {
    if (!valid)
      return;
    for (auto h : watches) {
      auto r = WaitForSingleObject(h, 0);
      if (r != WAIT_TIMEOUT) {
        dirs.clear();
        if (r != WAIT_OBJECT_0 || !FindNextChangeNotification(h))
          valid = false;
      }
    }
  }
};
static Store &state() {
  static Store *s = new Store();
  return *s;
}
static thread_local bool busy = false;
struct Guard {
  Guard() { busy = true; }
  ~Guard() { busy = false; }
};
static bool match(LPCWSTR p) {
  if (!p)
    return false;
  if (!wcsncmp(p, L"\\\\?\\", 4))
    p += 4;
  size_t n = wcslen(root);
  if (_wcsnicmp(p, root, n))
    return false;
  p += n;
  if (_wcsnicmp(p, L"\\sessions\\", 10) &&
      _wcsnicmp(p, L"\\archived_sessions\\", 19))
    return false;
  return !wcscmp(wcsrchr(p, L'\\'), L"\\*") && !wcsstr(p, L"..");
}
static HANDLE WINAPI start(LPCWSTR name, FINDEX_INFO_LEVELS level, LPVOID data,
                           FINDEX_SEARCH_OPS search, LPVOID filter,
                           DWORD flags) {
  if (busy || !match(name) || !data || filter ||
      search != FindExSearchNameMatch || level > FindExInfoBasic)
    return first(name, level, data, search, filter, flags);
  Guard g;

  if (!cache)
    return first(name, level, data, search, filter, flags);
  Store &s = state();
  lock_guard<mutex> lk(s.mu);
  s.poll();
  if (!s.valid)
    return first(name, level, data, search, filter, flags);
  bool on = s.gate && WaitForSingleObject(s.gate, 0) == WAIT_OBJECT_0 &&
            !s.omitted.empty();
  if (s.narrow != on) {
    s.dirs.clear();
    s.narrow = on;
  }
  wstring key =
      wstring(name) + L":" + to_wstring(level) + L":" + to_wstring(flags);
  if (s.dirs.size() > 4096)
    s.dirs.clear();
  auto &v = s.dirs[key];
  if (v && v->complete) {
    auto h = reinterpret_cast<HANDLE>(new char);
    *(WIN32_FIND_DATAW *)data = v->rows->at(0);
    s.cursors.emplace(h, Cursor{v, 1, true});
    return h;
  }
  HANDLE h = first(name, level, data, search, filter, flags);
  if (h != INVALID_HANDLE_VALUE) {
    v = make_shared<Snapshot>();
    v->rows = make_shared<Listing>();
    if (on) {
      wstring prefix = name;
      if (prefix.rfind(L"\\\\?\\", 0) == 0)
        prefix.erase(0, 4);
      prefix.erase(0, wcslen(root) + 1);
      prefix.pop_back();
      WIN32_FIND_DATAW row = *(WIN32_FIND_DATAW *)data;
      do {
        if (!s.omitted.count(prefix + row.cFileName))
          v->rows->push_back(row);

      } while (nextfile(h, &row));
      auto err = GetLastError();
      closefile(h);
      if (err != ERROR_NO_MORE_FILES || v->rows->empty()) {
        v.reset();
        return first(name, level, data, search, filter, flags);
      }
      v->complete = true;
      *(WIN32_FIND_DATAW *)data = v->rows->at(0);
      h = reinterpret_cast<HANDLE>(new char);
      s.cursors.emplace(h, Cursor{v, 1, true});

      return h;
    }
    v->rows->push_back(*(WIN32_FIND_DATAW *)data);
    s.cursors.emplace(h, Cursor{v, 1, false});
  }
  return h;
}
static BOOL WINAPI more(HANDLE h, LPWIN32_FIND_DATAW data) {
  if (!cache || busy)
    return nextfile(h, data);
  Guard g;
  Store &s = state();
  unique_lock<mutex> lk(s.mu);
  auto i = s.cursors.find(h);
  if (i == s.cursors.end()) {
    lk.unlock();
    return nextfile(h, data);
  }
  auto &c = i->second;
  if (c.cached) {
    if (c.pos >= c.list->rows->size()) {
      SetLastError(ERROR_NO_MORE_FILES);
      return FALSE;
    }
    *data = (*c.list->rows)[c.pos++];
    return TRUE;
  }
  BOOL ok = nextfile(h, data);
  if (ok) {
    if (c.list->rows->size() >= 65536) {
      s.cursors.erase(i);
      s.dirs.clear();
      s.valid = false;
    } else
      c.list->rows->push_back(*data);
  } else if (GetLastError() == ERROR_NO_MORE_FILES)
    c.list->complete = true;
  return ok;
}
static BOOL WINAPI finish(HANDLE h) {
  if (!cache || busy)
    return closefile(h);
  Guard g;
  Store &s = state();
  unique_lock<mutex> lk(s.mu);
  auto i = s.cursors.find(h);
  bool cached = false;
  if (i != s.cursors.end()) {
    cached = i->second.cached;

    s.cursors.erase(i);
  }
  lk.unlock();
  if (cached) {
    delete reinterpret_cast<char *>(h);
    return TRUE;
  }
  return closefile(h);
}

extern "C" __declspec(dllexport) void HistoryCache() {}
#pragma comment(linker, "/export:HistoryCache,@1")
BOOL WINAPI DllMain(HINSTANCE, DWORD why, LPVOID) {
  if (why != DLL_PROCESS_ATTACH)
    return TRUE;
  DetourRestoreAfterWith();
  wchar_t signal[128]{};
  auto length = GetEnvironmentVariableW(L"CODIREX_CACHE_READY", signal, 128);
  SetEnvironmentVariableW(L"CODIREX_CACHE_READY", nullptr);
  auto n = GetEnvironmentVariableW(L"CODIREX_CACHE_ROOT", root, MAX_PATH);
  auto a = GetEnvironmentVariableW(L"CODIREX_CACHE_PLAN", plan, MAX_PATH);
  auto b = GetEnvironmentVariableW(L"CODIREX_CACHE_EVENT", gateName, 128);
  for (auto name :
       {L"CODIREX_CACHE_ROOT", L"CODIREX_CACHE_PLAN", L"CODIREX_CACHE_EVENT"})
    SetEnvironmentVariableW(name, nullptr);
  if (!n || n >= MAX_PATH)
    return TRUE;
  if (!a || a >= MAX_PATH || !b || b >= 128)
    plan[0] = 0;
  if (DetourTransactionBegin())
    return TRUE;
  if (DetourUpdateThread(GetCurrentThread()) ||
      DetourAttach(&(PVOID &)first, start) ||
      DetourAttach(&(PVOID &)nextfile, more) ||
      DetourAttach(&(PVOID &)closefile, finish)) {
    DetourTransactionAbort();
    return TRUE;
  }
  cache = DetourTransactionCommit() == NO_ERROR;
  if (cache && length && length < 128) {
    if (auto event = OpenEventW(EVENT_MODIFY_STATE, FALSE, signal)) {
      SetEvent(event);
      CloseHandle(event);
    }
  }
  return TRUE;
}
