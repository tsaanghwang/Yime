#include "TouchFrontendEndpoint.h"
#include "ConfirmedTextCommit.h"
#include "TouchDeploymentIdentity.h"
#include "TouchFrontendDiagnostic.h"
#include "ModuleState.h"
#include "Installed18uArchitecture.h"
#include <windows.h>
#include <sddl.h>
#include <inputscope.h>
#include <cstring>
#include <wrl/client.h>
#include <nlohmann/json.hpp>
#include <atomic>
#include <memory>
#include <string>
#include <string_view>
#include <vector>
#include <stdexcept>
#include <algorithm>
#include <climits>

using Microsoft::WRL::ComPtr;
using json = nlohmann::json;
namespace td = yime::touchdiag;
namespace {
void observe(td::Recorder* recorder, td::Record record) noexcept {
    if (recorder) recorder->emit(record);
}
td::Action diagnosticAction(const std::string& key, bool hasText) noexcept {
    if (hasText) return td::Action::Insert;
    if (key == "Backspace") return td::Action::Backspace;
    if (key == "Delete") return td::Action::Delete;
    if (key == "ArrowLeft") return td::Action::ArrowLeft;
    if (key == "ArrowRight") return td::Action::ArrowRight;
    if (key == "LineStart") return td::Action::LineStart;
    if (key == "LineEnd") return td::Action::LineEnd;
    if (key == "LineUp") return td::Action::LineUp;
    if (key == "LineDown") return td::Action::LineDown;
    if (key == "PageUp") return td::Action::PageUp;
    if (key == "PageDown") return td::Action::PageDown;
    if (key == "Home") return td::Action::Home;
    if (key == "End") return td::Action::End;
    if (key == "SelectAll") return td::Action::SelectAll;
    if (key == "Enter") return td::Action::Enter;
    if (key == "Tab") return td::Action::Tab;
    return td::Action::None;
}
int diagnosticRejection(const char* reason) noexcept {
    if (!reason) return 0;
    // Stable numeric vocabulary only; never emit arbitrary reason strings.
    constexpr const char* reasons[] = {
        "activation-ended", "key-focus-missing", "thread-focus-missing", "thread-focus-unavailable",
        "profile-unavailable", "profile-inactive", "lease-inactive", "callback-thread-mismatch",
        "foreground-changed", "focus-changed", "focus-owner-mismatch", "no-focused-document",
        "document-changed", "no-top-context", "context-changed", "context-status-unavailable",
        "context-read-only", "context-loading", "generation-exhausted", "stale-activation", "stale-generation"
    };
    for (int i = 0; i < static_cast<int>(std::size(reasons)); ++i)
        if (std::string_view(reason) == reasons[i]) return i + 1;
    return -1;
}
constexpr DWORD MaxFrame = 16384;
void require(bool ok) { if (!ok) throw std::runtime_error("18u frontend request rejected"); }
struct Handle {
    HANDLE h = nullptr;
    ~Handle() { if (h && h != INVALID_HANDLE_VALUE) CloseHandle(h); }
};
std::vector<BYTE> userToken(HANDLE token) {
    DWORD n = 0; GetTokenInformation(token, TokenUser, nullptr, 0, &n);
    require(n && n < 65536); std::vector<BYTE> result(n);
    require(GetTokenInformation(token, TokenUser, result.data(), n, &n) != FALSE);
    return result;
}
std::wstring frontendImage() {
    HMODULE module = nullptr;
    require(GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
        reinterpret_cast<LPCWSTR>(&frontendImage), &module) != FALSE);
    wchar_t path[32768]; DWORD n = GetModuleFileNameW(module, path, 32768);
    require(n && n < 32768);
    std::wstring root(path, n);
    auto split = root.find_last_of(L"\\/"); require(split != std::wstring::npos); root.resize(split);
    split = root.find_last_of(L"\\/"); require(split != std::wstring::npos); root.resize(split);
    return root + L"\\frontend\\YimeTouchKeyboard.exe";
}
HANDLE authenticate(HANDLE pipe, const char*& reason) {
    reason = "native-host-required";
    require(Installed18uNativeProcess(GetCurrentProcess()));
    reason = "peer-process-unavailable";
    ULONG pid = 0; require(GetNamedPipeClientProcessId(pipe, &pid) && pid && pid != GetCurrentProcessId());
    Handle process; process.h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE, FALSE, pid);
    require(process.h && WaitForSingleObject(process.h, 0) == WAIT_TIMEOUT);
    reason = "native-peer-required";
    require(Installed18uNativeProcess(process.h));
    wchar_t image[32768]; DWORD size = 32768;
    require(QueryFullProcessImageNameW(process.h, 0, image, &size) != FALSE);
    reason = "peer-image-mismatch";
    require(_wcsicmp(std::wstring(image, size).c_str(), frontendImage().c_str()) == 0);
    DWORD a = 0, b = 0;
    reason = "peer-session-mismatch";
    require(ProcessIdToSessionId(pid, &a) && ProcessIdToSessionId(GetCurrentProcessId(), &b) && a == b);
    Handle left, right;
    reason = "peer-token-unavailable";
    require(OpenProcessToken(process.h, TOKEN_QUERY, &left.h) && OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &right.h));
    auto lu = userToken(left.h), ru = userToken(right.h);
    reason = "peer-user-mismatch";
    require(EqualSid(reinterpret_cast<TOKEN_USER*>(lu.data())->User.Sid, reinterpret_cast<TOKEN_USER*>(ru.data())->User.Sid) != FALSE);
    TOKEN_STATISTICS ls{}, rs{}; DWORD n = 0;
    reason = "peer-token-unavailable";
    require(GetTokenInformation(left.h, TokenStatistics, &ls, sizeof(ls), &n) && n == sizeof(ls));
    require(GetTokenInformation(right.h, TokenStatistics, &rs, sizeof(rs), &n) && n == sizeof(rs));
    reason = "peer-logon-mismatch";
    require(ls.AuthenticationId.LowPart == rs.AuthenticationId.LowPart && ls.AuthenticationId.HighPart == rs.AuthenticationId.HighPart);
    // A normal frontend must not gain an elevated application's edit rights.
    auto integrity = [](HANDLE token) {
        DWORD size = 0; GetTokenInformation(token, TokenIntegrityLevel, nullptr, 0, &size);
        require(size && size < 65536); std::vector<BYTE> buffer(size);
        require(GetTokenInformation(token, TokenIntegrityLevel, buffer.data(), size, &size) != FALSE);
        auto sid = reinterpret_cast<TOKEN_MANDATORY_LABEL*>(buffer.data())->Label.Sid;
        require(IsValidSid(sid) && *GetSidSubAuthorityCount(sid) > 0);
        return *GetSidSubAuthority(sid, *GetSidSubAuthorityCount(sid) - 1);
    };
    reason = "peer-integrity-mismatch";
    require(integrity(left.h) == integrity(right.h));
    HANDLE result = process.h; process.h = nullptr; return result;
}
std::wstring wide(const std::string& text) {
    require(!text.empty() && text.size() <= 4096 && text.find('\0') == std::string::npos);
    int n = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, text.data(), static_cast<int>(text.size()), nullptr, 0);
    require(n > 0); std::wstring result(n, L'\0');
    require(MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, text.data(), static_cast<int>(text.size()), &result[0], n) == n);
    return result;
}
struct ForegroundIdentity { HWND window; DWORD thread; DWORD process; HWND focus; HWND root; };
ForegroundIdentity foregroundIdentity() noexcept {
    HWND window = GetForegroundWindow(); DWORD process = 0;
    GUITHREADINFO gui{sizeof(gui)};
    if (!GetGUIThreadInfo(0, &gui)) return {window, 0, 0, nullptr, nullptr};
    DWORD thread = GetWindowThreadProcessId(gui.hwndFocus, &process);
    return {window, thread, process, gui.hwndFocus, GetAncestor(gui.hwndFocus, GA_ROOT)};
}
struct Eligibility;
const char* actualEligibility(const Eligibility&) noexcept;
const char* observedEligibility(const Eligibility&, td::Recorder*) noexcept;
struct Eligibility {
    ComPtr<ITfThreadMgr> manager;
    ComPtr<ITfInputProcessorProfileMgr> profiles;
    GUID clsid{}, profile{};
    bool alive = true, keyFocused = true, threadFocused = true;
    const char* (*query)(const Eligibility&) noexcept = actualEligibility;
    const char* rejection(td::Recorder* diagnostic = nullptr) const noexcept {
        observe(diagnostic, {td::Stage::Eligibility, S_OK, false, 0, 0, 0,
            (alive ? 1ULL : 0ULL) | (keyFocused ? 2ULL : 0ULL) | (threadFocused ? 4ULL : 0ULL)});
        if (!alive) return "activation-ended";
        if (!keyFocused) return "key-focus-missing";
        if (!threadFocused) return "thread-focus-missing";
        return query == actualEligibility ? observedEligibility(*this, diagnostic) : query(*this);
    }
};
const char* actualEligibility(const Eligibility& state) noexcept {
    return observedEligibility(state, nullptr);
}
const char* observedEligibility(const Eligibility& state, td::Recorder* diagnostic) noexcept {
    BOOL focused = FALSE;
    if (!state.manager) return "thread-focus-unavailable";
    const HRESULT threadResult = state.manager->IsThreadFocus(&focused);
    observe(diagnostic, {td::Stage::ThreadFocus, threadResult, true, 0, 0, 0, 0, focused});
    if (threadResult != S_OK) return "thread-focus-unavailable";
    if (!focused) return "thread-focus-missing";
    TF_INPUTPROCESSORPROFILE active{};
    if (!state.profiles) return "profile-unavailable";
    const HRESULT result = state.profiles->GetActiveProfile(GUID_TFCAT_TIP_KEYBOARD, &active);
    observe(diagnostic, {td::Stage::ActiveProfile, result, true, 0, 0, 0, active.dwProfileType,
        IsEqualGUID(active.clsid, state.clsid), IsEqualGUID(active.guidProfile, state.profile)});
    if (FAILED(result)) return "profile-unavailable";
    if (result != S_OK || active.dwProfileType != TF_PROFILETYPE_INPUTPROCESSOR ||
        !IsEqualGUID(active.clsid, state.clsid) || !IsEqualGUID(active.guidProfile, state.profile))
        return "profile-inactive";
    return nullptr;
}
struct SessionIdentity {
    std::string activationId;
    uint64_t generation = 1;
    bool exhausted = false;
    bool advance() noexcept {
        if (generation == UINT64_MAX) { exhausted = true; return false; }
        ++generation; return true;
    }
    const char* rejection(const json& request) const {
        if (exhausted) return "generation-exhausted";
        if (!request.contains("activationId") || !request["activationId"].is_string() ||
            request["activationId"].get<std::string>() != activationId) return "stale-activation";
        if (!request.contains("generation") || !request["generation"].is_number_unsigned() ||
            request["generation"].get<uint64_t>() != generation) return "stale-generation";
        return nullptr;
    }
};
// One receipt per endpoint. It survives pipe retirement, never TIP teardown.
// Its original TSF identities are retained to exclude ABA through a reused HWND.
struct Completion {
    std::string id;
    HWND root=nullptr, focus=nullptr;
    ComPtr<ITfDocumentMgr> document;
    ComPtr<ITfContext> context;
    // TSF identity only. The activation hash on disk is not a document ID.
    ComPtr<ITfContextView> reviewView;
    bool retired=false;
    // Only the original request can record a final outcome. A queued key may
    // outlive all its window procedures (for example an asynchronous paste).
    enum class Evidence { None, BeforeDispatch, ZeroInserted, AppliedTSF, ClosedUnknown };
    // Only the owning STA can claim this request, once. Revocation during
    // apply cannot produce a no-op or authorize another writer.
    enum class Right { Reserved, Queued, Executing, Drained, Sealed };
    Right right=Right::Reserved;
    std::string activation;
    HRESULT callbackResult=E_PENDING;
    bool requestReturned=false, possibleEffect=false, directOnly=false, noOp=false;

    void refuse() noexcept {
        if (finished() || (right!=Right::Reserved && right!=Right::Queued)) return;
        right=Right::Sealed;
        running=false;
        evidence=Evidence::BeforeDispatch;
    }
    bool claim() noexcept {
        if (right!=Right::Queued || finished()) return false;
        right=Right::Executing;
        return true;
    }
    // Called only by the dispatcher after both stacks have unwound. All
    // direct TSF writes are inside the claim; there are no posted child edits.
    void publish() noexcept {
        if (!guarded || !requestReturned || right!=Right::Drained) return;
        right=Right::Sealed;
        running=false;
        if (callbackResult==S_OK)
            evidence=noOp ? Evidence::BeforeDispatch : Evidence::AppliedTSF;
        else if (!possibleEffect) evidence=Evidence::BeforeDispatch;
        else if (directOnly) evidence=Evidence::ClosedUnknown;
        // Uncontrolled external effects still cannot supply terminal evidence.
    }
    Evidence evidence=Evidence::None;
    bool guarded=false, running=true;
    bool finished() const noexcept { return evidence!=Evidence::None; }
    std::string result() const {
        if (evidence==Evidence::AppliedTSF) return "done32r2-"+id;
        if (evidence==Evidence::ClosedUnknown) return "closed32r2-"+id;
        if (finished()) return "none32r2-"+id;
        return running ? "busy32r2-"+id : "unknown";
    }
};
struct Lease {
    std::shared_ptr<Completion> completion;
    std::string reservation; // invalidated with this binding, never transferable
    WCHAR closing = 0;
    ComPtr<ITfThreadMgr> manager;
    ComPtr<ITfDocumentMgr> document;
    ComPtr<ITfContext> context;
    std::shared_ptr<Eligibility> eligibility;
    DWORD thread = GetCurrentThreadId();
    HWND window = nullptr;
    HWND focus = nullptr;
    bool active = false, completed = false, attempted = false;
    enum class NoOp { None, DeleteBoundary, NavigationLimit };
    NoOp noOp = NoOp::None;
    HRESULT outcome = E_PENDING;
    mutable td::Recorder diagnostic;
    ForegroundIdentity (*foreground)() noexcept = foregroundIdentity;
    const char* checkTarget(const ForegroundIdentity& current) const noexcept {
        if (current.window != window) return "foreground-changed";
        if (!focus || current.focus != focus || current.root != window) return "focus-changed";
        if (current.thread != thread || current.process != GetCurrentProcessId()) return "focus-owner-mismatch";
        return nullptr;
    }
    const char* rejection(td::Recorder* trace = nullptr) const noexcept {
        const auto current = foreground();
        // Only observations from the existing checks; no extra COM/focus reads.
        observe(trace, {td::Stage::Foreground, S_OK, false, thread, current.thread, current.process,
            (current.window == window ? 1ULL : 0ULL) | (current.focus == focus && focus ? 2ULL : 0ULL) |
            (current.root == window ? 4ULL : 0ULL), active, GetCurrentThreadId() == thread});
        if (!active) return "lease-inactive";
        if (GetCurrentThreadId() != thread) return "callback-thread-mismatch";
        if (!eligibility) return "profile-unavailable";
        if (const auto why = eligibility->rejection(trace)) return why;
        if (const auto why = checkTarget(current)) return why;
        ComPtr<ITfDocumentMgr> doc; ComPtr<ITfContext> top;
        if (!manager) return "no-focused-document";
        HRESULT queryResult = manager->GetFocus(&doc);
        observe(trace, {td::Stage::Document, queryResult, true, 0, 0, 0, 0, doc != nullptr, doc.Get() == document.Get()});
        if (FAILED(queryResult) || !doc) return "no-focused-document";
        if (doc.Get() != document.Get()) return "document-changed";
        queryResult = doc->GetTop(&top);
        observe(trace, {td::Stage::Context, queryResult, true, 0, 0, 0, 0, top != nullptr, top.Get() == context.Get()});
        if (FAILED(queryResult) || !top) return "no-top-context";
        if (top.Get() != context.Get()) return "context-changed";
        TF_STATUS status{};
        queryResult = context->GetStatus(&status);
        observe(trace, {td::Stage::Status, queryResult, true, 0, 0, status.dwStaticFlags, status.dwDynamicFlags});
        if (queryResult != S_OK) return "context-status-unavailable";
        if (status.dwDynamicFlags & TS_SD_READONLY) return "context-read-only";
        if (status.dwDynamicFlags & TS_SD_LOADING) return "context-loading";
        // A host COM call above may reenter a TSF revocation notification.
        if (!active || !eligibility->alive) return "lease-inactive";
        return nullptr;
    }
    // Manual recovery requires an unambiguous TSF document, its base
    // context (not a temporary pushed context) and the original active view.
    ComPtr<ITfContextView> reviewIdentity() const noexcept {
        ComPtr<ITfDocumentMgr> owner;
        ComPtr<ITfContext> base;
        ComPtr<ITfContextView> view;
        TF_STATUS status{};
        if (!active || !document || !context ||
            context->GetDocumentMgr(&owner)!=S_OK || owner.Get()!=document.Get() ||
            document->GetBase(&base)!=S_OK || base.Get()!=context.Get() ||
            context->GetStatus(&status)!=S_OK || (status.dwStaticFlags & TS_SS_TRANSITORY) ||
            (status.dwDynamicFlags & TS_SD_LOADING) ||
            context->GetActiveView(&view)!=S_OK || !view || !valid()) return {};
        return view;
    }
    bool valid(td::Recorder* trace = nullptr) const noexcept {
        const char* why = rejection(trace);
        observe(trace, {td::Stage::Lease, S_OK, false, 0, 0, 0, 0, why == nullptr, diagnosticRejection(why)});
        return why == nullptr;
    }
    // A queued callback can outlive its original view even when HWND, manager
    // and context do not change. Check the captured claim after host reentry.
    bool validForEdit(const std::shared_ptr<Completion>& original, td::Recorder* trace = nullptr) const noexcept {
        if (!valid(trace)) return false;
        if (!original || !original->guarded) return true;
        const auto executing = [&] {
            return active && eligibility && eligibility->alive && completion==original &&
                   original->right==Completion::Right::Executing && !original->retired;
        };
        if (!executing()) return false;
        ComPtr<ITfContextView> view;
        const HRESULT hr=context->GetActiveView(&view);
        // Preserve synchronous range-only hosts without a view. Never let
        // an asynchronous callback adopt a view it could not pin at reserve.
        const bool same=original->reviewView
            ? hr==S_OK && view.Get()==original->reviewView.Get()
            : !original->requestReturned && hr!=S_OK && !view;
        if (!same) original->retired=true;
        view.Reset();
        return same && executing();
    }
};
// Pure observation: querying status cannot bind, revive, advance a generation,
// perform an edit, or erase an uncertain outcome in the frontend.
const char* sessionRejection(const SessionIdentity& identity, const std::shared_ptr<Lease>& lease,
    const json& request, td::Recorder* diagnostic = nullptr) {
    if (const auto why = identity.rejection(request)) {
        observe(diagnostic, {td::Stage::Lease, S_OK, false, 0, 0, 0, 0, 0, diagnosticRejection(why)});
        return why;
    }
    const char* why = lease ? lease->rejection(diagnostic) : "lease-inactive";
    observe(diagnostic, {td::Stage::Lease, S_OK, false, 0, 0, 0, 0, why == nullptr, diagnosticRejection(why)});
    return why;
}

// Navigation/deletion use Unicode scalar boundaries, not half a surrogate pair.
HRESULT step(ITfRange* range, TfEditCookie cookie, int direction, td::Recorder* diagnostic = nullptr,
             LONG* actualShift = nullptr, bool strict = false) {
    ComPtr<ITfRange> probe; HRESULT hr = range->Clone(&probe);
    observe(diagnostic, {td::Stage::Clone, hr, true}); if (FAILED(hr)) return hr;
    LONG moved = 0;
    if (direction < 0) hr = probe->ShiftStart(cookie, -2, &moved, nullptr);
    else hr = probe->ShiftEnd(cookie, 2, &moved, nullptr);
    observe(diagnostic, {td::Stage::ProbeShift, hr, true, direction < 0 ? -2 : 2, moved});
    if (FAILED(hr)) return hr;
    WCHAR text[2]{}; ULONG count = 0;
    hr = probe->GetText(cookie, 0, text, 2, &count);
    observe(diagnostic, {td::Stage::ProbeText, hr, true, 2, 0, count}); if (FAILED(hr)) return hr;
    if (strict) {
        if (count>2 || LONG(count)!=direction*moved) return E_UNEXPECTED;
        if (count) {
            const WCHAR adjacentUnit=direction<0 ? text[count-1] : text[0];
            if ((IS_HIGH_SURROGATE(adjacentUnit) || IS_LOW_SURROGATE(adjacentUnit)) &&
                !(count==2 && IS_HIGH_SURROGATE(text[0]) && IS_LOW_SURROGATE(text[1]))) return E_UNEXPECTED;
        }
    }
    int width = count == 2 && text[0] >= 0xd800 && text[0] <= 0xdbff && text[1] >= 0xdc00 && text[1] <= 0xdfff ? 2 : 1;
    if (strict && !count) {if (actualShift) *actualShift=0; return S_OK;}
    if (strict && count==2 && text[0]==L'\r' && text[1]==L'\n') width=2;
    if (direction < 0) hr = range->ShiftStart(cookie, -width, &moved, nullptr);
    else hr = range->ShiftEnd(cookie, width, &moved, nullptr);
    observe(diagnostic, {td::Stage::StepShift, hr, true, direction < 0 ? -width : width, moved, count, 0, width == 2});
    if (SUCCEEDED(hr)) {
        if (actualShift) {
            if (moved != 0 && moved != direction * width) return E_UNEXPECTED;
            *actualShift = moved;
        }
        hr = range->Collapse(cookie, direction < 0 ? TF_ANCHOR_START : TF_ANCHOR_END);
        observe(diagnostic, {td::Stage::Collapse, hr, true, 0, 0, 0, 0, direction < 0 ? TF_ANCHOR_START : TF_ANCHOR_END});
    }
    return hr;
}

std::wstring_view pairMarks(std::string_view key) noexcept {
    if (key == "PairRound") return L"（）";
    if (key == "PairSquare") return L"【】";
    if (key == "PairBook") return L"《》";
    if (key == "PairSingle") return L"‘’";
    if (key == "PairDouble") return L"“”";
    if (key == "PairASCII") return L"()";
    return {};
}

bool lineNavigation(std::string_view key) noexcept {
    return key=="LineUp" || key=="LineDown" || key=="LineStart" || key=="LineEnd" ||
           key=="PageUp" || key=="PageDown";
}

// New verbs have no execution fence until explicitly audited. A clipboard
// write is external. Plain paste only reads it and commits via the TSF range.
enum class EditCapability { Unsupported, DirectRange, ClipboardWrite };
EditCapability editCapability(std::string_view text,std::string_view key,bool extend) noexcept {
    if (!text.empty()) return key.empty() && !extend ? EditCapability::DirectRange : EditCapability::Unsupported;
    if (key=="ArrowLeft" || key=="ArrowRight" || key=="Home" || key=="End" ||
        key=="LineUp" || key=="LineDown") return EditCapability::DirectRange;
    if (extend) return EditCapability::Unsupported;
    if (key=="CopyText") return EditCapability::ClipboardWrite;
    if (key=="Enter" || key=="Tab" || key=="Backspace" || key=="Delete" ||
        key=="SelectAll" || key=="LineStart" || key=="LineEnd" || key=="PageUp" ||
        key=="PageDown" || key=="PasteText" || !pairMarks(key).empty())
        return EditCapability::DirectRange;
    return EditCapability::Unsupported;
}

// Explicit edit keys and shortcuts interpreted by the application. They are handed over as key
// events on the host thread, never as a TSF selection or deletion. Text keeps
// its TSF route. An action never moves to the other route after a failure.
WORD hostKeyCode(std::string_view key) noexcept {
    if (key == "ArrowLeft") return VK_LEFT;
    if (key == "ArrowRight") return VK_RIGHT;
    if (key == "LineUp") return VK_UP;
    if (key == "LineDown") return VK_DOWN;
    if (key == "LineStart") return VK_HOME;
    if (key == "LineEnd") return VK_END;
    if (key == "PageUp") return VK_PRIOR;
    if (key == "PageDown") return VK_NEXT;
    if (key == "Backspace") return VK_BACK;
    if (key == "Delete") return VK_DELETE;
    return 0;
}

// No raw virtual keys or arbitrary modifier combinations on the wire.
struct Shortcut { WORD modifier = 0, target = 0; };
Shortcut shortcutFor(std::string_view key) noexcept {
    if (key == "CtrlA") return {VK_CONTROL, 'A'};
    if (key == "CtrlC") return {VK_CONTROL, 'C'};
    if (key == "CtrlX") return {VK_CONTROL, 'X'};
    if (key == "CtrlV") return {VK_CONTROL, 'V'};
    if (key == "CtrlZ") return {VK_CONTROL, 'Z'};
    if (key == "CtrlY") return {VK_CONTROL, 'Y'};
    if (key == "CtrlS") return {VK_CONTROL, 'S'};
    if (key == "ShiftLeft") return {VK_SHIFT, VK_LEFT};
    if (key == "ShiftRight") return {VK_SHIFT, VK_RIGHT};
    if (key == "ShiftUp") return {VK_SHIFT, VK_UP};
    if (key == "ShiftDown") return {VK_SHIFT, VK_DOWN};
    return {};
}
// The high half marks a key issued by this product. The low half names one
// registered action. This identifies our own key. It is not a credential.
static_assert(sizeof(ULONG_PTR) == 8, "host keys require a native 64-bit text service");
constexpr ULONG_PTR HostKeyMark = static_cast<ULONG_PTR>(0x59494D45ull << 32);
constexpr ULONG_PTR HostKeyMarkMask = static_cast<ULONG_PTR>(0xFFFFFFFFull << 32);
// Experimental value. Counted from registration to the moment the host thread
// takes the press. It bounds how long a queued key may wait. It cannot prove
// that the application kept its focus during that time.
constexpr LONGLONG HostKeyValidMs = 10;
constexpr ULONGLONG HostKeyWaitMs = 1000;
constexpr const char* HostKeyExpired = "key-expired";
constexpr const char* HostKeyModifier = "key-modifier-held";
constexpr const char* HoldStopped = "hold-stopped";

// During a bound session record only the most recent pointing action on
// this host UI thread. Do not inspect characters, coordinates or controls.
// A tap on our non-activating keyboard runs on a different thread. A new
// press in the host can precede its TSF focus notification (same HWND).
thread_local ULONGLONG lastHostPress = 0;
bool interruptsHold(UINT message) noexcept {
    switch (message) {
    case WM_LBUTTONDOWN: case WM_LBUTTONDBLCLK: case WM_RBUTTONDOWN:
    case WM_MBUTTONDOWN: case WM_NCLBUTTONDOWN: case WM_POINTERDOWN:
    case WM_TOUCH: // Conservative: any host touch packet ends an old hold.
        return true;
    default: return false;
    }
}
LRESULT CALLBACK observeHostPress(int code, WPARAM removed, LPARAM arg) noexcept {
    if (code == HC_ACTION && removed == PM_REMOVE && arg &&
        interruptsHold(reinterpret_cast<const MSG*>(arg)->message))
        lastHostPress = GetTickCount64();
    return CallNextHookEx(nullptr, code, removed, arg);
}
struct HoldContact {
    HWND window = nullptr;
    ULONG_PTR token = 0;
    ULONGLONG started = 0;
};
bool liveContact(const HoldContact& contact, HANDLE peer, HHOOK observer) noexcept {
    DWORD pid = 0;
    return observer && peer && contact.window && contact.token && contact.started > lastHostPress &&
        contact.started <= GetTickCount64() && GetWindowThreadProcessId(contact.window, &pid) &&
        pid && pid == GetProcessId(peer) && IsWindowVisible(contact.window) &&
        reinterpret_cast<ULONG_PTR>(GetPropW(contact.window, L"Yime18u.ActiveHold.v1")) == contact.token;
}

UINT sendHostKey(WORD vk, ULONG_PTR tag, bool releaseOnly) noexcept {
    INPUT events[2]{};
    const WORD scan = static_cast<WORD>(MapVirtualKeyW(vk, MAPVK_VK_TO_VSC));
    const DWORD extended = vk == VK_BACK ? 0 : KEYEVENTF_EXTENDEDKEY;
    for (int i = 0; i < 2; ++i) {
        events[i].type = INPUT_KEYBOARD;
        events[i].ki.wVk = vk; events[i].ki.wScan = scan;
        events[i].ki.dwFlags = extended | (i ? KEYEVENTF_KEYUP : 0);
        events[i].ki.dwExtraInfo = tag;
    }
    return releaseOnly ? SendInput(1, events + 1, sizeof(INPUT)) : SendInput(2, events, sizeof(INPUT));
}
// Submit a balanced chord in one batch. A latched touch never leaves
// Windows holding a modifier between actions. On partial insertion queue
// only the missing releases, never the target press.
UINT sendShortcut(Shortcut chord, ULONG_PTR tag, decltype(&SendInput) insert) noexcept {
    INPUT events[4]{};
    for (int i=0; i<4; ++i) {
        const bool target = i==1 || i==2;
        auto& e = events[i];
        e.type = INPUT_KEYBOARD;
        e.ki.wVk = target ? chord.target : chord.modifier;
        e.ki.wScan = static_cast<WORD>(MapVirtualKeyW(e.ki.wVk, MAPVK_VK_TO_VSC));
        if (target && chord.modifier==VK_SHIFT) e.ki.dwFlags = KEYEVENTF_EXTENDEDKEY;
        if (i>=2) e.ki.dwFlags |= KEYEVENTF_KEYUP;
        e.ki.dwExtraInfo = tag;
    }
    const UINT n = insert(4, events, sizeof(INPUT));
    if (n==2) insert(2, events+2, sizeof(INPUT));
    else if (n==1 || n==3) insert(1, events+3, sizeof(INPUT));
    return n;
}
// Async state can already reflect the queued modifier UP. The receiving
// thread must see the requested modifier and no foreign one on target DOWN.
bool shortcutState(WORD expected) noexcept {
    for (const int vk : {VK_SHIFT, VK_CONTROL, VK_MENU, VK_LWIN, VK_RWIN}) {
        const bool down = (GetKeyState(vk) & 0x8000) != 0;
        if (down != (vk == expected)) return false;
        if (vk != expected && (GetAsyncKeyState(vk) & 0x8000)) return false;
    }
    return true;
}
bool targetHeld(WORD vk) noexcept {
    return ((GetAsyncKeyState(vk) | GetKeyState(vk)) & 0x8000) != 0;
}
ULONG_PTR hostKeyExtra() noexcept { return static_cast<ULONG_PTR>(GetMessageExtraInfo()); }
// A held physical modifier would turn Delete into Cut or an arrow into a selection.
bool hostModifierHeld() noexcept {
    for (const int vk : {VK_SHIFT, VK_CONTROL, VK_MENU, VK_LWIN, VK_RWIN})
        if ((GetAsyncKeyState(vk) | GetKeyState(vk)) & 0x8000) return true;
    return false;
}
LONGLONG hostKeyNow() noexcept { LARGE_INTEGER v{}; QueryPerformanceCounter(&v); return v.QuadPart; }
LONGLONG hostKeyFrequency() noexcept {
    LARGE_INTEGER v{}; QueryPerformanceFrequency(&v); return v.QuadPart > 0 ? v.QuadPart : 1;
}
// Replaced only by the memory test. The installed service uses the defaults.
struct HostKeyPlatform {
    bool (*live)(const HoldContact&, HANDLE, HHOOK) noexcept = liveContact;
    UINT (*send)(WORD, ULONG_PTR, bool) noexcept = sendHostKey;
    decltype(&SendInput) insert = SendInput;
    bool (*matches)(WORD) noexcept = shortcutState;
    bool (*targetDown)(WORD) noexcept = targetHeld;
    ULONG_PTR (*extra)() noexcept = hostKeyExtra;
    bool (*modifierHeld)() noexcept = hostModifierHeld;
    LONGLONG (*now)() noexcept = hostKeyNow;
    LONGLONG frequency = hostKeyFrequency();
};
}
#include "CopyReceipt.h"
namespace {
struct HostKey {
    CopyTrace trace;
    std::shared_ptr<CopyWatch> watch;
    HoldContact hold;
    enum class Decision { Pending, Allow, Veto };
    ULONG_PTR tag = 0;
    WORD vk = 0, modifier = 0;
    LONGLONG armed = 0;
    ULONGLONG deadline = 0;
    std::shared_ptr<Lease> lease;
    uint64_t generation = 0;
    Decision decision = Decision::Pending;
    const char* why = nullptr;
    bool down = false, downEaten = false, up = false, checking = false, uncertain = false;
};

LONG pageRows(const RECT& area, const RECT& caret) noexcept {
    const auto height = static_cast<long long>(area.bottom) - area.top;
    const auto line = static_cast<long long>(caret.bottom) - caret.top;
    if (height <= 0 || line <= 0) return 10;
    // Retain one line of overlap for orientation on a full page.
    return static_cast<LONG>(std::clamp(height/line - 1, 1LL, 256LL));
}

// For wrapped prose, estimate a page from the first and last visible
// baselines at the same x. Do not mistake a partly filled last page or a
// clipped hit for a complete screen. Never use this to bypass TSF.
LONG visibleSpan(ITfContextView* view, TfEditCookie cookie, const RECT& area, const RECT& box) noexcept {
    const LONG height=box.bottom-box.top;
    if (height<=0 || area.bottom-area.top<2*height) return 0;
    ComPtr<ITfRange> start, end;
    auto hit=[&](LONG y, ITfRange** out){
        POINT pt{box.left,y};
        RECT bounds{}; BOOL clipped=FALSE;
        return view->GetRangeFromPoint(cookie,&pt,GXFPF_NEAREST|GXFPF_ROUND_NEAREST,out)==S_OK &&
            *out && view->GetTextExt(cookie,*out,&bounds,&clipped)==S_OK && !clipped &&
            bounds.top<=y && y<bounds.bottom;
    };
    if (!hit(area.top+height/2,&start) || !hit(area.bottom-1-height/2,&end)) return 0;
    LONG order=0;
    if (start->CompareStart(cookie,end.Get(),TF_ANCHOR_START,&order)!=S_OK || order>=0 ||
        start->ShiftEndToRange(cookie,end.Get(),TF_ANCHOR_START)!=S_OK) return 0;
    WCHAR buf[8192]; ULONG count=0;
    if (start->GetText(cookie,0,buf,8192,&count)!=S_OK || count>=8192) return 0;
    return LONG(count);
}

// Compute a destination before a single SetSelection. View geometry is
// optional; no host text or coordinates leave the current edit session.
HRESULT navigateRows(ITfContext* context, ComPtr<ITfRange>& caret, TfEditCookie cookie,
                     std::string_view key, td::Recorder* diagnostic, bool& changed) noexcept {
    changed=false;
    const bool page = key=="PageUp" || key=="PageDown";
    const bool back = key=="LineUp" || key=="LineStart" || key=="PageUp";
    const bool edge = key=="LineStart" || key=="LineEnd";
    LONG lines = page ? 10 : 1, visible=0;
    ComPtr<ITfContextView> view;
    RECT area{}, box{};
    BOOL clipped=FALSE;
    if (context->GetActiveView(&view)==S_OK && view &&
        view->GetScreenExt(&area)==S_OK && area.right>area.left && area.bottom>area.top &&
        view->GetTextExt(cookie,caret.Get(),&box,&clipped)==S_OK && !clipped && box.bottom>box.top) {
        if (page) {
            lines = pageRows(area, box);
            visible = visibleSpan(view.Get(), cookie, area, box);
        } else {
            const LONG height=box.bottom-box.top;
            POINT pt{box.left, box.top+height/2};
            if (edge) pt.x = back ? area.left : area.right-1;
            else pt.y += back ? -height : height;
            ComPtr<ITfRange> hit;
            RECT dest{};
            LONG order=0;
            // Accept only a point on the intended visible row. A clipped
            // viewport edge cannot stand in for the next offscreen row.
            if (PtInRect(&area,pt) &&
                view->GetRangeFromPoint(cookie,&pt,GXFPF_NEAREST|GXFPF_ROUND_NEAREST,&hit)==S_OK && hit &&
                hit->Collapse(cookie,TF_ANCHOR_START)==S_OK &&
                hit->CompareStart(cookie,caret.Get(),TF_ANCHOR_START,&order)==S_OK &&
                ((edge && !order) || (back ? order<0 : order>0)) &&
                view->GetTextExt(cookie,hit.Get(),&dest,&clipped)==S_OK && !clipped &&
                dest.top<=pt.y && pt.y<dest.bottom &&
                (edge || (back ? dest.bottom<=box.top : dest.top>=box.bottom))) {
                caret=std::move(hit);
                changed=order!=0;
                observe(diagnostic, {td::Stage::RowHit, S_OK, true, back ? -1 : 1, (order>0)-(order<0)});
                return S_OK;
            }
        }
    }

    // Text-only geometry for offscreen positions or views with no reliable
    // hit testing. Work in UTF-16 offsets, but preserve a scalar column.
    constexpr LONG limit=16384;
    ComPtr<ITfRange> span;
    if (caret->Clone(&span)!=S_OK || !span) return E_FAIL;
    LONG left=0, right=0;
    if (span->ShiftStart(cookie,-limit,&left,nullptr)!=S_OK || left>0 || left < -limit ||
        span->ShiftEnd(cookie,limit,&right,nullptr)!=S_OK || right<0 || right>limit) return E_FAIL;
    const LONG at=-left, size=right-left;
    if (!size) {
        observe(diagnostic, {td::Stage::RowBoundary, S_OK, false, back ? -1 : 1});
        return S_OK;
    }
    std::wstring buf;
    try { buf.resize(size); } catch (...) { return E_OUTOFMEMORY; }
    ULONG count=0;
    if (span->GetText(cookie,0,buf.data(),size,&count)!=S_OK || count!=ULONG(size)) return E_FAIL;
    auto newline=[&](LONG i){return buf[i]==L'\r' || buf[i]==L'\n';};
    auto advance=[&](LONG i,LONG stop){
        return i+((i+1<stop && IS_HIGH_SURROGATE(buf[i]) && IS_LOW_SURROGATE(buf[i+1])) ? 2 : 1);
    };
    LONG start=at,end=at;
    while (start && !newline(start-1)) --start;
    while (end<size && !newline(end)) ++end;
    LONG target=back?start:end;
    if (!edge) {
        target=at;
        LONG column=0;
        for (LONG i=start;i<at;i=advance(i,at)) ++column;
        for (LONG n=0;n<lines;++n) {
            if (back) {
                if (!start) {
                    if (!page || left==-limit) break;
                    target=0; break;
                }
                end=start-1;
                if (end && buf[end]==L'\n' && buf[end-1]==L'\r') --end;
                start=end;
                while (start && !newline(start-1)) --start;
                if (!start && left==-limit) break;
            } else {
                if (end==size) {
                    if (page && right<limit) target=size;
                    break;
                }
                start=end+1;
                if (start<size && buf[end]==L'\r' && buf[start]==L'\n') ++start;
                end=start;
                while (end<size && !newline(end)) ++end;
            }
            target=start;
            for (LONG i=0; i<column && target<end; ++i) target=advance(target,end);
        }
    }
    if (page && visible>0 && std::abs(target-at)>visible) {
        // Use the visible character span only when a logical row would
        // skip past the measured page (soft wrapping).
        const LONG candidate=at+(back?-visible:visible);
        const LONG lo=(std::min)(candidate,at), hi=(std::max)(candidate,at);
        LONG breaks=0;
        for (LONG i=lo;i<hi;++i)
            if (buf[i]==L'\r' || (buf[i]==L'\n' && (!i || buf[i-1]!=L'\r'))) ++breaks;
        if (breaks<lines) target=candidate;
    }
    if (target>0 && target<size && ((IS_LOW_SURROGATE(buf[target]) && IS_HIGH_SURROGATE(buf[target-1])) ||
        (buf[target]==L'\n' && buf[target-1]==L'\r'))) target += back ? -1 : 1;
    // Never mistake a capped read for a document boundary.
    const bool capped = (!target && left==-limit) || (target==size && right==limit);
    if (target==at || capped) {
        observe(diagnostic, {td::Stage::RowBoundary, S_OK, false, back ? -1 : 1, 0, 0, 0, capped});
        return S_OK;
    }
    LONG moved=0;
    HRESULT hr = target<at ? caret->ShiftStart(cookie,target-at,&moved,nullptr)
                           : caret->ShiftEnd(cookie,target-at,&moved,nullptr);
    // Report direction only. No offsets, document text or extra host queries.
    observe(diagnostic, {td::Stage::RowShift, hr, true, target<at ? -1 : 1, (moved>0)-(moved<0)});
    if (hr!=S_OK || moved!=target-at) return E_FAIL;
    changed=true;
    return caret->Collapse(cookie,target<at ? TF_ANCHOR_START : TF_ANCHOR_END);
}


// Only explicit plain-text operations. No content crosses the pipe or goes
// into a receipt. The memory target never opens the Windows clipboard.
constexpr ULONG plainLimit = 4096;
bool validPlain(const std::wstring& value) noexcept {
    return !value.empty() && value.size()<=plainLimit &&
        value.find(L'\0')==std::wstring::npos && value.find(L'\ufffc')==std::wstring::npos &&
        WideCharToMultiByte(CP_UTF8,WC_ERR_INVALID_CHARS,value.data(),
            static_cast<int>(value.size()),nullptr,0,nullptr,nullptr)>0;
}
bool readPlainRange(ITfRange* range,TfEditCookie cookie,std::wstring& value) {
    ComPtr<ITfRange> copy;
    if (range->Clone(&copy)!=S_OK || !copy) return false;
    WCHAR buf[plainLimit]; ULONG count=0; BOOL empty=FALSE;
    if (copy->GetText(cookie,TF_TF_MOVESTART,buf,plainLimit,&count)!=S_OK ||
        !count || count>plainLimit || copy->IsEmpty(cookie,&empty)!=S_OK || !empty) return false;
    value.assign(buf,count);
    return validPlain(value);
}
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
struct MemoryClipboard32 {
    std::wstring value;
    bool busy=false, failAfterEmpty=false;
    unsigned writes=0;
};
MemoryClipboard32 memoryClipboard32;
#else
bool readOpenText(std::wstring& value) {
    HANDLE h=GetClipboardData(CF_UNICODETEXT);
    if (!h) return false;
    const SIZE_T size=GlobalSize(h)/sizeof(WCHAR);
    const auto* first=static_cast<const WCHAR*>(GlobalLock(h));
    if (!first) return false;
    struct Unlock {HANDLE h; ~Unlock(){GlobalUnlock(h);}} unlock{h};
    const auto* limit=first+(std::min)(size,SIZE_T(plainLimit+1));
    const auto* end=std::find(first,limit,L'\0');
    if (end==limit || end==first) return false;
    value.assign(first,end);
    return validPlain(value);
}
bool copyAllowed(Lease& lease,TfEditCookie cookie,ITfRange* range) {
    if (GetWindowLongPtrW(lease.focus,GWL_STYLE)&ES_PASSWORD) {
        WCHAR cls[32]{};
        if (!GetClassNameW(lease.focus,cls,32) || !_wcsicmp(cls,L"Edit") || !_wcsnicmp(cls,L"RichEdit",8)) return false;
    }
    constexpr GUID scopeID={0x1713dd5a,0x68e7,0x4a5b,{0x9a,0xf6,0x59,0x2a,0x59,0x5c,0x77,0x8d}};
    ComPtr<ITfReadOnlyProperty> prop;
    if (lease.context->GetAppProperty(scopeID,&prop)!=S_OK || !prop) return false;
    VARIANT v{}; const HRESULT hr=prop->GetValue(cookie,range,&v);
    ComPtr<ITfInputScope> scope;
    if (hr==S_OK && v.vt==VT_UNKNOWN && v.punkVal) v.punkVal->QueryInterface(IID_PPV_ARGS(&scope));
    const bool unspecified=(hr==S_FALSE || hr==S_OK) && v.vt==VT_EMPTY;
    VariantClear(&v);
    if (!scope) return unspecified;
    InputScope* list=nullptr; UINT count=0;
    bool ok=scope->GetInputScopes(&list,&count)==S_OK && (!count || list);
    for (UINT i=0;ok && i<count;++i)
        if (list[i]==IS_PASSWORD || list[i]==IS_NUMERIC_PASSWORD || list[i]==IS_PRIVATE) ok=false;
    CoTaskMemFree(list);
    return ok;
}
#endif
bool transferPlain32(Lease& lease,const std::shared_ptr<Completion>& original,
                     bool copy,std::wstring& value,bool& changed) {
    if (!lease.validForEdit(original)) return false;
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
    auto& clip=memoryClipboard32;
    if (clip.busy) return false;
    if (!copy) {value=clip.value;return validPlain(value);}
    changed=true; ++clip.writes; clip.value.clear();
    if (clip.failAfterEmpty) return false;
    clip.value=value;
    return clip.value==value;
#else
    if (!OpenClipboard(lease.focus)) return false;
    struct Close {bool opened=true; ~Close(){if(opened) CloseClipboard();}
        bool finish(){opened=false;return CloseClipboard()!=FALSE;}} close;
    if (!copy) return readOpenText(value) && close.finish();
    const auto bytes=(value.size()+1)*sizeof(WCHAR);
    HGLOBAL h=GlobalAlloc(GMEM_MOVEABLE,bytes);
    if (!h) return false;
    void* p=GlobalLock(h);
    if (!p) {GlobalFree(h);return false;}
    memcpy(p,value.c_str(),bytes); GlobalUnlock(h);
    if (!lease.validForEdit(original)) {GlobalFree(h);return false;}
    changed=true;
    if (!EmptyClipboard() || !lease.validForEdit(original) || !SetClipboardData(CF_UNICODETEXT,h)) {
        GlobalFree(h);return false;
    }
    std::wstring actual;
    return readOpenText(actual) && actual==value && close.finish();
#endif
}
HRESULT checkSelection32(ITfContext* context,TfEditCookie cookie,ITfRange* expected,TfActiveSelEnd active) {
    TF_SELECTION actual{}; ULONG count=0;
    HRESULT hr=context->GetSelection(cookie,TF_DEFAULT_SELECTION,1,&actual,&count);
    ComPtr<ITfRange> r; r.Attach(actual.range);
    if (hr!=S_OK || count!=1 || !r || actual.style.fInterimChar) return FAILED(hr) ? hr : E_UNEXPECTED;
    LONG first=1,last=1; BOOL empty=FALSE;
    hr=r->CompareStart(cookie,expected,TF_ANCHOR_START,&first);
    if (hr!=S_OK || first) return FAILED(hr) ? hr : E_UNEXPECTED;
    hr=r->CompareEnd(cookie,expected,TF_ANCHOR_END,&last);
    if (hr!=S_OK || last) return FAILED(hr) ? hr : E_UNEXPECTED;
    hr=r->IsEmpty(cookie,&empty);
    if (hr!=S_OK) return FAILED(hr) ? hr : E_UNEXPECTED;
    return (empty || active==TF_AE_NONE || active==actual.style.ase) ? S_OK : E_UNEXPECTED;
}

bool verifyPaste32(ITfContext* context,TfEditCookie cookie,ITfRange* inserted,
                   const std::wstring& value,bool selected) noexcept {
    if (selected) return checkSelection32(context,cookie,inserted,TF_AE_NONE)==S_OK;
    try {
        std::wstring actual;
        return readPlainRange(inserted,cookie,actual) && actual==value;
    } catch (...) {return false;}
}

class Edit final : public ITfEditSession {
public:
    Edit(std::shared_ptr<Lease> lease, std::wstring text, std::string key, bool extend)
        : lease_(std::move(lease)), text_(std::move(text)), key_(std::move(key)), extend_(extend) {
        completion_=lease_->completion;
        lease_->diagnostic.action = diagnosticAction(key_, !text_.empty() && key_.empty());
        lease_->diagnostic.extend = extend_;
        YimeModuleAddRef();
    }
    ~Edit() { YimeModuleRelease(); }
    void hold(HoldContact contact,HANDLE peer,HHOOK observer) noexcept {
        hold_=contact; peer_=peer; observer_=observer;
    }
    STDMETHODIMP QueryInterface(REFIID iid, void** out) override {
        if (!out) return E_POINTER; *out = nullptr;
        if (iid != __uuidof(IUnknown) && iid != __uuidof(ITfEditSession)) return E_NOINTERFACE;
        *out = static_cast<ITfEditSession*>(this); AddRef(); return S_OK;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return ++refs_; }
    STDMETHODIMP_(ULONG) Release() override { auto n = --refs_; if (!n) delete this; return n; }
    STDMETHODIMP DoEditSession(TfEditCookie cookie) override {
        if (GetCurrentThreadId()!=lease_->thread || entered_.exchange(true) || lease_->completion!=completion_ ||
            (completion_ && completion_->finished())) return E_ABORT;
        const bool controlled=completion_ && completion_->guarded;
        if (controlled && !completion_->claim()) return E_ABORT;
        HRESULT hr = E_ABORT;
        auto* diagnostic = &lease_->diagnostic;
        lease_->noOp = Lease::NoOp::None;
        observe(diagnostic, {td::Stage::Callback});
        // This check is deliberately inside the actual edit callback.
        if (lease_->validForEdit(completion_,diagnostic) && live()) { lease_->attempted = true; hr = apply(cookie); }
        lease_->outcome = hr; lease_->completed = true;
        if (controlled) {
            completion_->callbackResult=hr;
            completion_->possibleEffect=changed_;
            completion_->noOp=lease_->noOp!=Lease::NoOp::None;
        } else if (completion_) {
            completion_->running=false;
            if (!lease_->attempted || (hr==S_OK && lease_->noOp!=Lease::NoOp::None) ||
                (completion_->guarded && !changed_ && hr!=S_OK))
                completion_->evidence=Completion::Evidence::BeforeDispatch;
            else if (hr==S_OK) completion_->evidence=Completion::Evidence::AppliedTSF;
        }
        observe(diagnostic, {td::Stage::Complete, hr, true, 0, 0, 0, 0, lease_->attempted, lease_->completed});
        // No external calls after draining. Publication is a separate STA turn.
        if (controlled) completion_->right=Completion::Right::Drained;
        return hr;
    }
private:
    // Set before an external effect or from the shared insertion observer
    // immediately on return, even on HRESULT failure. Never retry partial work.
    bool changed_=false;
    HoldContact hold_{};
    HANDLE peer_=nullptr;
    HHOOK observer_=nullptr;
    bool live() const noexcept {
        return !hold_.token || (lease_->active && liveContact(hold_,peer_,observer_));
    }
    HRESULT apply(TfEditCookie cookie) noexcept {
        auto* context = lease_->context.Get();
        auto* diagnostic = &lease_->diagnostic;
        const auto pair = pairMarks(key_);
        if (pair.empty() && text_.empty() && key_!="Backspace") lease_->closing = 0;
        auto commit = [&](const std::wstring& value, bool inside) {
            using namespace yime::experiment;
            // Resolve the live selection at the host's insertion point. No
            // document snapshot or classification of the focused widget.
            return CommitConfirmedText(context, cookie, value, InsertedRange::Required,
                [&] { return lease_->validForEdit(completion_,diagnostic); },
                [&](CommitStep step, HRESULT result) {
                    switch (step) {
                    case CommitStep::Query:
                        observe(diagnostic, {td::Stage::QueryInsert, result, true}); break;
                    case CommitStep::Insert:
                        changed_=true;
                        observe(diagnostic, {td::Stage::InsertTextAtSelection, result, true}); break;
                    case CommitStep::Collapse:
                        observe(diagnostic, {td::Stage::Collapse, result, true, 0, 0, 0, 0, TF_ANCHOR_END}); break;
                    case CommitStep::Select:
                        observe(diagnostic, {td::Stage::SetSelection, result, true, 1, 0, 0, TF_AE_NONE}); break;
                    }
                }, inside, key_=="PasteText" ? verifyPaste32 : nullptr);
        };
        if (!text_.empty()) return commit(text_,false);
        TF_SELECTION selection{}; ULONG fetched = 0;
        HRESULT hr = context->GetSelection(cookie, TF_DEFAULT_SELECTION, 1, &selection, &fetched);
        observe(diagnostic, {td::Stage::GetSelection, hr, true, 1, selection.range != nullptr, fetched,
            static_cast<uint64_t>(selection.style.ase), selection.style.fInterimChar});
        ComPtr<ITfRange> range; range.Attach(selection.range);
        if (hr != S_OK || fetched != 1 || !range) return FAILED(hr) ? hr : E_FAIL;
        const bool guarded=completion_ && completion_->guarded;
        if (guarded && selection.style.fInterimChar) return E_ABORT;
        if (guarded && (key_=="CopyText" || key_=="PasteText")) {
            try {
                const bool copy=key_=="CopyText";
                std::wstring value;
                if (copy) {
#ifndef YIME_TOUCH_FRONTEND_MEMORY_TEST
                    if (!copyAllowed(*lease_,cookie,range.Get())) return E_ABORT;
#endif
                    if (!readPlainRange(range.Get(),cookie,value)) return E_ABORT;
                }
                hr=checkSelection32(context,cookie,range.Get(),selection.style.ase);
                if (hr!=S_OK) return hr;
                if (!transferPlain32(*lease_,completion_,copy,value,changed_) || !lease_->validForEdit(completion_)) return E_ABORT;
                hr=checkSelection32(context,cookie,range.Get(),selection.style.ase);
                if (hr!=S_OK) return hr;
                return copy ? S_OK : commit(value,false);
            } catch (...) {return E_OUTOFMEMORY;}
        }
        auto select = [&](ITfRange* r, TfActiveSelEnd end) -> HRESULT {
            if (!lease_->validForEdit(completion_,diagnostic)) return E_ABORT;
            TF_SELECTION value{}; value.range = r; value.style.ase = end; value.style.fInterimChar = FALSE;
            if (!changed_ && !live()) return E_ABORT;
            changed_=true;
            const HRESULT result = context->SetSelection(cookie, 1, &value);
            observe(diagnostic, {td::Stage::SetSelection, result, true, 1, 0, 0, static_cast<uint64_t>(end)});
            if (guarded && result==S_OK) {
                if (!lease_->validForEdit(completion_)) return E_UNEXPECTED;
                return checkSelection32(context,cookie,r,end);
            }
            return result;
        };
        auto collapse = [&](ITfRange* r, TfAnchor anchor) {
            const HRESULT result = r->Collapse(cookie, anchor);
            observe(diagnostic, {td::Stage::Collapse, result, true, 0, 0, 0, 0, anchor});
            return result;
        };
        auto clone = [&](ITfRange* r, ITfRange** copy) {
            const HRESULT result = r->Clone(copy);
            observe(diagnostic, {td::Stage::Clone, result, true});
            return result;
        };
        BOOL empty = FALSE; hr = range->IsEmpty(cookie, &empty);
        observe(diagnostic, {td::Stage::IsEmpty, hr, true, 0, 0, 0, 0, empty}); if (hr != S_OK) return FAILED(hr) ? hr : E_UNEXPECTED;
        if (!pair.empty()) {
            if (selection.style.fInterimChar) return E_ABORT;
            ComPtr<ITfRange> probe;
            if (clone(range.Get(), &probe)!=S_OK || !probe) return E_FAIL;
            if (empty && lease_->closing==pair[1]) {
                LONG moved=0; WCHAR next=0; ULONG count=0;
                if (probe->ShiftEnd(cookie,1,&moved,nullptr)!=S_OK) return E_FAIL;
                if (moved==1 && probe->GetText(cookie,0,&next,1,&count)==S_OK && count==1 && next==pair[1]) {
                    lease_->closing=0;
                    if (collapse(probe.Get(),TF_ANCHOR_END)!=S_OK) return E_FAIL;
                    return select(probe.Get(),TF_AE_NONE);
                }
            }
            try {
                std::wstring value(1,pair[0]);
                if (!empty) {
                    WCHAR selected[4096]; ULONG count=0; BOOL complete=FALSE;
                    if (probe->GetText(cookie,TF_TF_MOVESTART,selected,4096,&count)!=S_OK || !count ||
                        count>4096 || probe->IsEmpty(cookie,&complete)!=S_OK || !complete) return E_FAIL;
                    value.append(selected,count);
                }
                value.push_back(pair[1]);
                hr=commit(value,true);
                if (hr==S_OK) lease_->closing=pair[1];
                return hr;
            } catch (...) {return E_OUTOFMEMORY;}
        }
        // The host may expose only a fragment of its document. A stationary
        // target proves no movement here, not a visible document boundary.
        auto stationary = [&]() -> HRESULT {
            if (!lease_->validForEdit(completion_,diagnostic)) return E_ABORT;
            lease_->noOp = Lease::NoOp::NavigationLimit;
            return S_OK;
        };
        if (lineNavigation(key_) && !extend_) {
            if (collapse(range.Get(),selection.style.ase==TF_AE_START?TF_ANCHOR_START:TF_ANCHOR_END)!=S_OK) return E_FAIL;
            bool changed=false;
            if (navigateRows(context,range,cookie,key_,diagnostic,changed)!=S_OK) return E_FAIL;
            // Collapsing an existing selection is itself a real edit.
            if (empty && !changed) return stationary();
            return select(range.Get(),TF_AE_NONE);
        }
        if (key_ == "SelectAll") {
            ComPtr<ITfRange> start, end;
            hr = context->GetStart(cookie, &start); if (hr!=S_OK || !start) return E_FAIL;
            hr = context->GetEnd(cookie, &end); if (hr!=S_OK || !end) return E_FAIL;
            hr = start->ShiftEndToRange(cookie, end.Get(), TF_ANCHOR_END);
            observe(diagnostic, {td::Stage::ExtendRange, hr, true});
            return SUCCEEDED(hr) ? select(start.Get(), TF_AE_END) : hr;
        }
        if (key_ == "Backspace" || key_ == "Delete") {
            if (empty) {
                ComPtr<ITfRange> edge; hr = clone(range.Get(), &edge); if (FAILED(hr)) return hr;
                LONG moved = 0;
                hr = step(edge.Get(), cookie, key_ == "Backspace" ? -1 : 1, diagnostic, &moved, guarded);
                if (FAILED(hr)) return hr;
                if (hr!=S_OK) return E_FAIL;
                if (!moved) {
                    // A store may refuse movement even away from its boundary.
                    // Only a verified boundary can be a successful no-op.
                    ComPtr<ITfRange> limit;
                    hr = key_ == "Backspace" ? context->GetStart(cookie, &limit) : context->GetEnd(cookie, &limit);
                    if (FAILED(hr)) return hr;
                    if (hr != S_OK || !limit) return E_UNEXPECTED;
                    LONG order = 0;
                    hr = range->CompareStart(cookie, limit.Get(), TF_ANCHOR_START, &order);
                    observe(diagnostic, {td::Stage::CompareBoundary, hr, true, 0, order});
                    if (FAILED(hr)) return hr;
                    if (hr != S_OK || order != 0) return E_UNEXPECTED;
                    if (!lease_->validForEdit(completion_,diagnostic)) return E_ABORT;
                    // A TSF boundary can be inside the visible document.
                    // Report the verified no-op separately from a deletion.
                    lease_->noOp = Lease::NoOp::DeleteBoundary;
                    return S_OK;
                }
                hr = key_ == "Backspace" ? range->ShiftStartToRange(cookie, edge.Get(), TF_ANCHOR_START)
                    : range->ShiftEndToRange(cookie, edge.Get(), TF_ANCHOR_END);
                observe(diagnostic, {td::Stage::ExtendRange, hr, true});
                if (FAILED(hr)) return hr;
                // Movement of the cloned edge does not prove the final range
                // expanded. A lost range must never become a successful write.
                hr = range->IsEmpty(cookie, &empty);
                observe(diagnostic, {td::Stage::IsEmpty, hr, true, 0, 0, 0, 0, empty});
                if (FAILED(hr)) return hr;
                if (hr != S_OK || empty) return E_UNEXPECTED;
            }
            if (!lease_->validForEdit(completion_,diagnostic)) return E_ABORT;
            if (!live()) return E_ABORT;
            changed_=true;
            hr = range->SetText(cookie, 0, L"", 0);
            observe(diagnostic, {td::Stage::SetText, hr, true, 0, 0, 0, 0, 1}); if (FAILED(hr)) return hr;
            if (guarded) {
                if (hr!=S_OK || !lease_->validForEdit(completion_)) return E_UNEXPECTED;
                hr=range->IsEmpty(cookie,&empty);
                if (hr!=S_OK || !empty) return FAILED(hr) ? hr : E_UNEXPECTED;
            }
            hr = collapse(range.Get(), TF_ANCHOR_START);
            return hr==S_OK ? select(range.Get(), TF_AE_END) : hr;
        }
        const bool back = key_ == "ArrowLeft" || key_ == "Home";
        ComPtr<ITfRange> caret; hr = clone(range.Get(), &caret); if (FAILED(hr)) return hr;
        TfAnchor active = selection.style.ase == TF_AE_START ? TF_ANCHOR_START : TF_ANCHOR_END;
        hr = collapse(caret.Get(), extend_ ? active : back ? TF_ANCHOR_START : TF_ANCHOR_END);
        if (FAILED(hr)) return hr;
        if (lineNavigation(key_) && extend_) {
            bool changed=false;
            if (navigateRows(context,caret,cookie,key_,diagnostic,changed)!=S_OK) return E_FAIL;
            if (!changed) return stationary();
        } else if (key_ == "Home" || key_ == "End") {
            // Defined as document boundaries for this TSF route, independent of visual wrapping.
            caret.Reset(); hr = back ? context->GetStart(cookie, &caret) : context->GetEnd(cookie, &caret);
        } else if (empty || extend_) {
            LONG moved=0;
            hr = step(caret.Get(), cookie, back ? -1 : 1, diagnostic, &moved, guarded);
            if (FAILED(hr)) return hr;
            if (hr==S_OK && !moved) return stationary();
        }
        if (hr!=S_OK || !caret) return E_FAIL;
        if (!extend_) return select(caret.Get(), TF_AE_END);
        ComPtr<ITfRange> anchor; hr = clone(range.Get(), &anchor); if (FAILED(hr)) return hr;
        hr = collapse(anchor.Get(), active == TF_ANCHOR_START ? TF_ANCHOR_END : TF_ANCHOR_START);
        if (FAILED(hr)) return hr;
        LONG order = 0; hr = caret->CompareStart(cookie, anchor.Get(), TF_ANCHOR_START, &order);
        if (FAILED(hr)) return hr;
        if (order < 0) { hr = caret->ShiftEndToRange(cookie, anchor.Get(), TF_ANCHOR_END); return SUCCEEDED(hr) ? select(caret.Get(), TF_AE_START) : hr; }
        hr = anchor->ShiftEndToRange(cookie, caret.Get(), TF_ANCHOR_END);
        return SUCCEEDED(hr) ? select(anchor.Get(), TF_AE_END) : hr;
    }
    std::atomic<ULONG> refs_{1};
    std::shared_ptr<Lease> lease_;
    std::atomic<bool> entered_{false};
    std::shared_ptr<Completion> completion_;
    std::wstring text_;
    std::string key_;
    bool extend_;
};
}

struct TouchFrontendEndpoint::Impl : std::enable_shared_from_this<TouchFrontendEndpoint::Impl> {
    enum class Phase { Connecting, Reading, Editing, HostKey, Writing };
    HostKeyPlatform keys;
    HostKey hostKey;
    HHOOK pressObserver = nullptr;
    std::shared_ptr<Completion> receipt;
    // One bounded tombstone for a lost ACK. Never visible as edit evidence.
    std::shared_ptr<Completion> released;
    // A reservation may outlive a frontend crash between durable begin and
    // submission. Its revoked lease cannot dispatch. It cannot replace a write.
    std::shared_ptr<Completion> unused;
    void retireDocument(ITfDocumentMgr* document,ITfContext* context) noexcept {
        // Only explicit TSF lifetime events retire review identity. Pipe
        // turnover and a mere focus change do not prove endpoint death.
        for (const auto& item : {receipt,unused,released}) {
            if (item && ((!document && !context) || item->document.Get()==document ||
                         item->context.Get()==context)) item->retired=true;
        }
        invalidate();
    }
    void remember(const std::string& id, const std::shared_ptr<Lease>& original) {
        auto r=std::make_shared<Completion>();
        r->id=id; r->root=original->window; r->focus=original->focus;
        r->document=original->document; r->context=original->context;
        receipt=r;
        original->completion=r;
    }
    uint32_t hostKeySerial = 0;
    ComPtr<ITfThreadMgr> manager;
    TfClientId client;
    HWND window = nullptr;
    HMODULE module = nullptr;
    HANDLE pipe = INVALID_HANDLE_VALUE, peer = nullptr;
    OVERLAPPED io{};
    bool pending = false, closeAfterWrite = false;
    Phase phase = Phase::Connecting;
    std::string input, output;
    char buffer[MaxFrame + 1]{};
    uint64_t sequence = 0;
    // An opt-in observer shared by this endpoint's leases, never a protocol field.
    std::shared_ptr<td::Budget> diagnosticBudget;
    uint64_t diagnosticInstance = 0;
    bool diagnosticEnabled = false, diagnosticEdit = false, diagnosticRequested = false;
    SessionIdentity identity;
    std::shared_ptr<Eligibility> eligibility = std::make_shared<Eligibility>();
    ULONGLONG deadline = 0;
    std::shared_ptr<Lease> lease;
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
    bool memoryOnly = false;
    json memoryResponse;
    ForegroundIdentity (*memoryForeground)() noexcept = nullptr;
    // No COM activation, pipe, timer, real focus, or authentication in this path.
    Impl(ITfThreadMgr* m, TfClientId c, std::shared_ptr<Eligibility> state,
        const std::string& activation, ForegroundIdentity (*foreground)() noexcept)
        : manager(m), client(c), eligibility(std::move(state)), memoryOnly(true), memoryForeground(foreground) {
        identity.activationId = activation; YimeModuleAddRef();
    }
#endif
    Impl(ITfThreadMgr* m, TfClientId c, REFCLSID clsid, REFGUID profile, bool keyFocused) : manager(m), client(c) {
        if (td::Recorder::EnabledFromEnvironment()) {
            // Diagnostics cannot make activation fail when their budget cannot be allocated.
            try {
                static std::atomic<uint64_t> instances{0};
                diagnosticBudget = std::make_shared<td::Budget>();
                diagnosticInstance = ++instances;
                diagnosticEnabled = diagnosticInstance != 0;
            } catch (...) {}
        }
        eligibility->manager = m; eligibility->clsid = clsid; eligibility->profile = profile;
        eligibility->keyFocused = keyFocused;
        require(SUCCEEDED(CoCreateInstance(CLSID_TF_InputProcessorProfiles, nullptr, CLSCTX_INPROC_SERVER,
            IID_PPV_ARGS(&eligibility->profiles))));
        GUID activation{}; require(SUCCEEDED(CoCreateGuid(&activation)));
        wchar_t value[40]{}; require(StringFromGUID2(activation, value, 40) != 0);
        for (const auto* p = value; *p; ++p) identity.activationId.push_back(static_cast<char>(*p));
        io.hEvent = CreateEventW(nullptr, TRUE, FALSE, nullptr); require(io.hEvent != nullptr);
        YimeModuleAddRef();
    }
    ~Impl() {
        eligibility->alive = false;
        invalidate(); closePipe();
        if (window) {
            RemovePropW(window, YIME_TOUCH_FRONTEND_PREFIX_W L"TrayFocus");
            KillTimer(window, 1); DestroyWindow(window);
        }
        if (module) UnregisterClassW(L"Yime18uFrontendThread.v1", module);
        if (io.hEvent) CloseHandle(io.hEvent);
        YimeModuleRelease();
    }
    void invalidate() noexcept {
        if (pressObserver) {
            UnhookWindowsHookEx(pressObserver);
            pressObserver = nullptr;
        }
        if (lease && lease->active) {
            lease->active = false;
            identity.advance();
            // Revocation is a barrier only BEFORE the callback can enter apply.
            // An outstanding callback checks active again after its COM calls.
            if (!receipt && !lease->reservation.empty() && unused && unused->id==lease->reservation) {
                unused->refuse();
                lease->reservation.clear();
            }
            auto proof=lease->completion;
            if (proof && proof->guarded) proof->refuse();
        }
    }
    ULONG_PTR nextHostKeyTag() noexcept {
        if (!hostKeySerial) hostKeySerial = static_cast<uint32_t>(keys.now()) ^
            (GetCurrentProcessId() * 2654435761u) ^ (GetCurrentThreadId() * 40503u);
        hostKeySerial = hostKeySerial * 1664525u + 1013904223u;
        if (!hostKeySerial) hostKeySerial = 1;
        return HostKeyMark | hostKeySerial;
    }
    bool expiredHostKey() const noexcept {
        const LONGLONG elapsed = keys.now() - hostKey.armed;
        return elapsed < 0 || elapsed > HostKeyValidMs * keys.frequency / 1000;
    }
    // A held press is provisional on the trace path. Only a cancellable
    // key-down callback for the original context can grant final permission.
    bool modifiersConflict() const noexcept {
        return hostKey.modifier ? !keys.matches(hostKey.modifier) : keys.modifierHeld();
    }
    void decideHostKey(bool canVeto, ITfContext* receiver) noexcept {
        const ULONG_PTR tag = hostKey.tag;
        const auto keyLease = hostKey.lease;
        const bool held = hostKey.hold.token != 0;
        const bool strict = held || hostKey.modifier;
        if (hostKey.checking) {
            hostKey.why = held ? HoldStopped : "lease-inactive";
            hostKey.decision = HostKey::Decision::Veto;
            return;
        }
        hostKey.checking = true;
        const char* why = nullptr;
        if (!keyLease || lease != keyLease || !keyLease->active || identity.generation != hostKey.generation)
            why = "lease-inactive";
        else if (strict && canVeto && receiver != keyLease->context.Get()) why = "context-changed";
        else if (expiredHostKey()) why = HostKeyExpired;
        else if (modifiersConflict()) why = HostKeyModifier;
        else why = keyLease->rejection();
        // COM can pump messages, retire the key, or consume its time budget.
        if (hostKey.tag != tag) return;
        hostKey.checking = false;
        if (hostKey.decision != HostKey::Decision::Pending) return;
        if (!why && strict) {
            if (lease != keyLease || !keyLease->active || identity.generation != hostKey.generation)
                why = "lease-inactive";
            else if (held && !keys.live(hostKey.hold, peer, pressObserver)) why = HoldStopped;
            else if (modifiersConflict()) why = HostKeyModifier;
            else why = keyLease->checkTarget(keyLease->foreground());
            if (!why && expiredHostKey()) why = HostKeyExpired;
            if (!why && !canVeto) return; // Trace alone cannot authorize another repeat.
        }
        hostKey.why = why;
        hostKey.decision = why ? HostKey::Decision::Veto : HostKey::Decision::Allow;
    }
    // Runs on the host thread while it takes a key message. Returns whether the
    // key must not reach the application. A trace observer can only watch.
    bool hostKeyEvent(WPARAM vk, bool down, bool canVeto, ITfContext* receiver = nullptr) noexcept {
        const ULONG_PTR extra = keys.extra();
        if ((extra & HostKeyMarkMask) != HostKeyMark) return false;
        // Modifier callbacks are not target acknowledgements. In particular
        // never swallow the balancing release after a target retired or focus moved.
        const bool ctrl = vk==VK_CONTROL || vk==VK_LCONTROL || vk==VK_RCONTROL;
        const bool shift = vk==VK_SHIFT || vk==VK_LSHIFT || vk==VK_RSHIFT;
        if (ctrl || shift) {
            if (!down) return false;
            return canVeto && (extra!=hostKey.tag || hostKey.modifier!=(ctrl ? VK_CONTROL : VK_SHIFT));
        }
        // Ours, but not the action registered here: late, retired, or taken by
        // another thread. It must not edit this document.
        if (!hostKey.tag || extra != hostKey.tag || vk != hostKey.vk) return canVeto;
        if (hostKey.watch) {
            auto& t=hostKey.trace;
            if (canVeto) t.tested=true;
            else if (down) {
                if (++t.downs==1) t.before=GetClipboardSequenceNumber();
            } else ++t.ups;
        }
        // A second cancellable DOWN must still belong to the same focus.
        // If it contradicts an earlier pass, the outcome can no longer be
        // reported as a known no-op. Never retry a possibly delivered key.
        const bool recheck = (hostKey.hold.token || hostKey.modifier) && down && canVeto &&
                             hostKey.decision == HostKey::Decision::Allow;
        if (recheck) hostKey.decision = HostKey::Decision::Pending;
        // A release cannot promote a trace-only press to delivered. A veto
        // remains final even if focus has returned before the next callback.
        if (down && hostKey.decision == HostKey::Decision::Pending) {
            decideHostKey(canVeto, receiver);
            if (hostKey.tag != extra) return canVeto;
            if (hostKey.watch && !canVeto && !hostKey.up && !hostKey.checking &&
                hostKey.decision==HostKey::Decision::Pending) hostKey.trace.checked=true;
            if ((hostKey.hold.token || hostKey.modifier) && hostKey.up) {
                hostKey.decision = HostKey::Decision::Veto;
                hostKey.uncertain = true;
            }
            if (recheck && hostKey.decision != HostKey::Decision::Allow) hostKey.uncertain = true;
        }
        const bool veto = hostKey.decision == HostKey::Decision::Veto;
        if (down) {
            hostKey.down = true;
            if (veto && canVeto) hostKey.downEaten = true;
        } else {
            hostKey.up = true;
        }
        return veto && canVeto;
    }
    void closePipe() noexcept {
        if (diagnosticEdit && lease) lease->diagnostic.emit({td::Stage::Disconnect,
            diagnosticRequested ? lease->outcome : E_PENDING, diagnosticRequested && lease->completed,
            0, 0, 0, 0, diagnosticRequested && lease->attempted, diagnosticRequested && lease->completed});
        invalidate(); lease.reset();
        hostKey = HostKey{}; // A key that arrives later is no longer registered here.
        if (pipe != INVALID_HANDLE_VALUE) {
            if (pending) { CancelIoEx(pipe, &io); DWORD count = 0; GetOverlappedResult(pipe, &io, &count, TRUE); }
            CloseHandle(pipe); pipe = INVALID_HANDLE_VALUE;
        }
        if (peer) { CloseHandle(peer); peer = nullptr; }
        pending = false; input.clear(); output.clear(); sequence = 0; closeAfterWrite = false;
        diagnosticEdit = diagnosticRequested = false;
    }
    static LRESULT CALLBACK Proc(HWND h, UINT message, WPARAM w, LPARAM l) noexcept {
        auto* self = reinterpret_cast<Impl*>(GetWindowLongPtrW(h, GWLP_USERDATA));
        if (message == WM_NCCREATE) {
            self = static_cast<Impl*>(reinterpret_cast<CREATESTRUCTW*>(l)->lpCreateParams);
            SetWindowLongPtrW(h, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(self));
        }
        if (self && ((message == WM_TIMER && w == 1) ||
            (message == CopyWake && self->phase==Phase::HostKey && self->hostKey.trace.since))) {
            // RequestEditSession may synchronously reenter profile deactivation.
            // Pin the dispatcher until that entire host callback has returned.
            auto keep = self->weak_from_this().lock();
            if (keep) keep->tick();
            return 0;
        }
        if (message == WM_NCDESTROY) SetWindowLongPtrW(h, GWLP_USERDATA, 0);
        return DefWindowProcW(h, message, w, l);
    }
    // A display hint on our own message window only. It grants no editing
    // capability. All document/profile checks remain inside the TSF route.
    void publishTrayFocus() noexcept {
        if (!window) return;
        const bool active = eligibility->alive && eligibility->keyFocused && eligibility->threadFocused;
        SetPropW(window, YIME_TOUCH_FRONTEND_PREFIX_W L"TrayFocus",
            reinterpret_cast<HANDLE>(static_cast<ULONG_PTR>(active ? 1 : 2)));
    }
    void start() {
        require(GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
            reinterpret_cast<LPCWSTR>(&Proc), &module) != FALSE);
        WNDCLASSW cls{}; cls.lpfnWndProc = Proc; cls.hInstance = module; cls.lpszClassName = L"Yime18uFrontendThread.v1";
        require(RegisterClassW(&cls) || GetLastError() == ERROR_CLASS_ALREADY_EXISTS);
        window = CreateWindowExW(0, cls.lpszClassName, L"", 0, 0, 0, 0, 0, HWND_MESSAGE, nullptr, module, this);
        require(window && SetTimer(window, 1, 10, nullptr));
        listen();
        publishTrayFocus();
    }
    void resetIO() { require(!pending); ResetEvent(io.hEvent); io.Internal = io.InternalHigh = 0; io.Offset = io.OffsetHigh = 0; }
    void listen() {
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
        if (memoryOnly) { closePipe(); phase = Phase::Connecting; return; }
#endif
        closePipe(); resetIO();
        std::wstring name = L"\\\\.\\pipe\\" YIME_TOUCH_FRONTEND_PREFIX_W + std::to_wstring(GetCurrentProcessId()) + L"." + std::to_wstring(GetCurrentThreadId());
        pipe = CreateNamedPipeW(name.c_str(), PIPE_ACCESS_DUPLEX | FILE_FLAG_OVERLAPPED | FILE_FLAG_FIRST_PIPE_INSTANCE,
            PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS, 1, MaxFrame, MaxFrame, 0, nullptr);
        require(pipe != INVALID_HANDLE_VALUE);
        phase = Phase::Connecting; deadline = 0;
        if (ConnectNamedPipe(pipe, &io)) SetEvent(io.hEvent);
        else { DWORD e = GetLastError(); if (e == ERROR_PIPE_CONNECTED) SetEvent(io.hEvent); else { require(e == ERROR_IO_PENDING); pending = true; } }
    }
    void read() {
        phase = Phase::Reading; resetIO(); DWORD n = 0;
        if (ReadFile(pipe, buffer, MaxFrame - static_cast<DWORD>(input.size()), &n, &io)) { io.InternalHigh = n; SetEvent(io.hEvent); }
        else { require(GetLastError() == ERROR_IO_PENDING); pending = true; }
    }
    void reply(bool ok, const char* outcome, const char* reason = nullptr) {
        json response{{"version", 2}, {"sequence", sequence}, {"ok", ok}, {"outcome", outcome}, {"retryAllowed", false},
            {"activationId", identity.activationId}, {"generation", identity.generation}};
        if (reason) response["reason"] = reason;
        output = response.dump() + "\n";
        if (diagnosticEdit && lease) lease->diagnostic.emit({td::Stage::Reply,
            diagnosticRequested ? lease->outcome : E_PENDING, diagnosticRequested && lease->completed, 0, 0,
            std::string_view(outcome) == "applied" ? 1 : std::string_view(outcome) == "unknown" ? 2 : 3,
            identity.generation, ok, false});
        phase = Phase::Writing;
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
        if (memoryOnly) { memoryResponse = json::parse(output); return; }
#endif
        resetIO(); DWORD n = 0;
        if (WriteFile(pipe, output.data(), static_cast<DWORD>(output.size()), &n, &io)) { io.InternalHigh = n; SetEvent(io.hEvent); }
        else { require(GetLastError() == ERROR_IO_PENDING); pending = true; }
    }
    // Old key injection fixtures can still exercise delayed application effects.
    // The pipe never enables this path.
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
    bool legacyFixture=false;
#endif
    void dispatch() {
        auto q = json::parse(input); input.clear();
        require(q.is_object() && q.size() >= 3 && q.value("version", 0) == 2 &&
            q.at("sequence").is_number_unsigned() && sequence < UINT64_MAX && q.at("sequence").get<uint64_t>() == sequence + 1);
        ++sequence;
        auto op = q.at("operation").get<std::string>();
        if ((sequence==1 && op!="bind32r2") || op=="bind" || op=="reserve32" || op=="proof32" || op=="edit32" || op=="key32" || op=="settle32") {
            closeAfterWrite=true; reply(false,"unsupported"); return;
        }
        const bool guarded=op=="edit32r2" || op=="key32r2";
        if (guarded) op=op=="edit32r2" ? "edit" : "key";
        else if (op=="key" || op=="edit" || op=="terminal") {
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
            if (!memoryOnly || !legacyFixture)
#endif
            { closeAfterWrite=true; reply(false,"unsupported"); return; }
        }
        std::string rid;
        if ((op=="edit" || op=="key") && q.contains("recoveryId")) {
            rid=q.at("recoveryId").get<std::string>();
            require(rid.size()==32 && rid.find_first_not_of("0123456789abcdef")==std::string::npos &&
                    rid.find_first_not_of('0')!=std::string::npos);
            q.erase("recoveryId");
        }
        diagnosticEdit = op == "edit";
        diagnosticRequested = false;
        if (op == "bind32r2") {
            require(sequence == 1 && q.size() == 5 && q.at("window").is_number_unsigned() && q.at("focus").is_number_unsigned());
            require(identity.advance());
            const auto bindingLease = std::make_shared<Lease>();
            lease = bindingLease; bindingLease->manager = manager; bindingLease->eligibility = eligibility;
            bindingLease->diagnostic = td::Recorder(diagnosticBudget, diagnosticInstance);
            bindingLease->diagnostic.enabled = diagnosticEnabled;
            bindingLease->diagnostic.generation = identity.generation;
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
            if (memoryOnly) bindingLease->foreground = memoryForeground;
#endif
            bindingLease->window = reinterpret_cast<HWND>(q.at("window").get<uint64_t>());
            bindingLease->focus = reinterpret_cast<HWND>(q.at("focus").get<uint64_t>());
            auto reject = [&](const char* why) { invalidate(); closeAfterWrite = true; reply(false, "bind-rejected", why); };
            const HRESULT focusResult = manager->GetFocus(&bindingLease->document);
            if (lease != bindingLease) return;
            if (FAILED(focusResult) || !bindingLease->document) { reject("no-focused-document"); return; }
            const HRESULT contextResult = bindingLease->document->GetTop(&bindingLease->context);
            if (lease != bindingLease) return;
            if (FAILED(contextResult) || !bindingLease->context) { reject("no-top-context"); return; }
            bindingLease->active = true;
            const auto why = bindingLease->rejection();
            if (lease != bindingLease) return;
            if (why) { reject(why); return; }
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
            if (!memoryOnly)
#endif
            {
                // Thread-local and passive. Failure disables repeats only.
                pressObserver = SetWindowsHookExW(WH_GETMESSAGE, observeHostPress, nullptr, GetCurrentThreadId());
            }
            reply(true, "bound32r2"); return;
        }
        // Validation itself calls the host and may retire this binding. Keep
        // its recorder alive, then abandon old dispatch without touching a new one.
        const auto requestLease = lease;
        if (op=="reserve32r2" || op=="proof32r2" || op=="settle32r2") {
            const bool ack=op=="settle32r2";
            require(q.size()==(ack ? 6u : 5u));
            const auto live=receipt ? receipt : unused;
            const auto saved=live ? live : (ack ? released : nullptr);
            const auto why=sessionRejection(identity,requestLease,q);
            if (lease!=requestLease) return;
            if (why || !requestLease || !requestLease->active || identity.rejection(q) || live!=(receipt ? receipt : unused) || (!live && ack && saved!=released)) {
                reply(false,"unverified"); return;
            }
            if (op=="reserve32r2") {
                if (receipt || !requestLease->reservation.empty()) { reply(false,"occupied"); return; }
                GUID ticket{}; require(CoCreateGuid(&ticket)==S_OK);
                static constexpr char hex[]="0123456789abcdef";
                auto& id=requestLease->reservation;
                const auto bytes=reinterpret_cast<const unsigned char*>(&ticket);
                for (size_t i=0;i<sizeof(ticket);++i) {
                    id+=hex[bytes[i]>>4]; id+=hex[bytes[i]&15];
                }
                auto token=std::make_shared<Completion>();
                token->id=id; token->guarded=true; token->activation=identity.activationId;
                token->root=requestLease->window; token->focus=requestLease->focus;
                token->document=requestLease->document; token->context=requestLease->context;
                token->reviewView=requestLease->reviewIdentity();
                if (lease!=requestLease || !requestLease->active || identity.rejection(q)) return;
                unused=token;
                reply(true,("reserved32r2-"+id).c_str()); return;
            }
            if (!saved || !saved->guarded || saved->activation!=identity.activationId || saved->root!=requestLease->window ||
                saved->focus!=requestLease->focus || saved->document.Get()!=requestLease->document.Get() ||
                saved->context.Get()!=requestLease->context.Get()) {
                reply(false,"unverified"); return;
            }
            if (!ack) {
                const auto view=requestLease->reviewIdentity();
                if (lease!=requestLease) return;
                if (view && saved->reviewView.Get()!=view.Get()) saved->retired=true;
                if (!view || saved->retired || saved->reviewView.Get()!=view.Get() ||
                    !requestLease->active || identity.rejection(q) || saved!=(receipt ? receipt : unused)) {
                    reply(false,"unverified"); return;
                }
            }
            saved->publish();
            if (!ack) {
                reply(saved->finished() || saved->running,saved->result().c_str()); return;
            }
            if (!saved->finished() || q.at("recoveryId")!=saved->id) { reply(false,"unverified"); return; }
            if (requestLease->completion==saved) requestLease->completion.reset();
            auto previous=std::move(released);
            released=saved;
            receipt.reset(); unused.reset();
            reply(true,("settled32r2-"+saved->id).c_str()); return;
        }
        if (guarded) {
            if (!requestLease || receipt || !unused || unused->activation!=identity.activationId || unused->id!=rid || unused->finished() ||
                rid.empty() || requestLease->reservation!=rid) {
                reply(false,"unverified"); return;
            }
            requestLease->reservation.clear();
            receipt=std::move(unused);
            requestLease->completion=receipt;
            requestLease->attempted=requestLease->completed=false;
            if (identity.rejection(q) || !requestLease->active || op=="key" ||
                shortcutFor(q.value("key",std::string{})).target) {
                // No application-level completion capability. Never inject.
                receipt->refuse();
                reply(true,receipt->result().c_str()); return;
            }
        }
        if (op=="terminal") {
            require(q.size()==5);
            const auto saved=receipt;
            const auto why=sessionRejection(identity,requestLease,q);
            if (lease!=requestLease) return;
            if (!why && saved && saved==receipt && saved->finished() && requestLease &&
                requestLease->active && !identity.rejection(q) &&
                saved->root==requestLease->window && saved->focus==requestLease->focus &&
                saved->document.Get()==requestLease->document.Get() &&
                saved->context.Get()==requestLease->context.Get()) {
                const auto proof="final-v2-"+saved->id;
                reply(true,proof.c_str());
            } else reply(false,"unverified");
            return;
        }
        if (op == "status") {
            require(q.size() == 5);
            const auto why = sessionRejection(identity, requestLease, q);
            if (lease != requestLease) return;
            reply(true, why ? "unavailable" : "ready", why); return;
        }
        auto* diagnostic = diagnosticEdit && requestLease ? &requestLease->diagnostic : nullptr;
        if (diagnostic && diagnostic->enabled) {
            diagnostic->sequence = sequence;
            diagnostic->action = td::Action::None;
            diagnostic->extend = false;
            // Classify only fixed editing verbs; never pass request strings to the sink.
            auto keyField = q.find("key"), textField = q.find("text"), extendField = q.find("extend");
            if (keyField != q.end() && keyField->is_string())
                diagnostic->action = diagnosticAction(keyField->get_ref<const std::string&>(),
                    textField != q.end() && textField->is_string() && !textField->get_ref<const std::string&>().empty());
            if (extendField != q.end() && extendField->is_boolean()) diagnostic->extend = extendField->get<bool>();
            observe(diagnostic, {td::Stage::Begin, S_OK, false, 0, 0, 0, identity.generation});
        }
        const auto why = sessionRejection(identity, requestLease, q, diagnostic);
        if (lease != requestLease) return;
        if (guarded && (!receipt || requestLease->completion!=receipt || receipt->id!=rid)) return;
        if (guarded && !why && requestLease->completion->reviewView) {
            const auto original=requestLease->completion;
            const auto view=requestLease->reviewIdentity();
            if (lease!=requestLease || receipt!=original) return;
            if (!view || original->retired || view.Get()!=original->reviewView.Get() ||
                !requestLease->active || identity.rejection(q)) {
                original->retired=true;
                original->refuse();
                reply(true,original->result().c_str()); return;
            }
        }
        if (guarded && why) {
            receipt->refuse();
            reply(true,receipt->result().c_str()); return;
        }
        if (!guarded && (op=="key" || op=="edit")) {
            if (requestLease && !rid.empty()) {
                remember(rid,requestLease);
                if (lease!=requestLease) return;
                if (why) receipt->refuse();
            } else {
                receipt.reset();
                if (requestLease) requestLease->completion.reset();
            }
        }
        if (why) {
            closeAfterWrite = true; reply(false, op == "key" ? "key-rejected" : "failed", why); return;
        }
        if (op == "close") { require(q.size() == 5); closeAfterWrite = true; reply(true, "closed"); invalidate(); return; }
        if (op == "key") {
            require((q.size() == 6 || q.size() == 9) && q.at("key").is_string());
            const auto& name = q.at("key").get_ref<const std::string&>();
            const Shortcut chord = shortcutFor(name);
            const WORD vk = chord.target ? chord.target : hostKeyCode(name);
            require(vk != 0);
            auto rejectBeforeSend = [&](bool ok, const char* outcome, const char* cause=nullptr) {
                if (requestLease->completion)
                    requestLease->completion->evidence=Completion::Evidence::BeforeDispatch;
                reply(ok,outcome,cause);
            };
            HoldContact contact;
            if (q.size() == 9) {
                require(vk == VK_BACK || vk == VK_DELETE || vk == VK_LEFT || vk == VK_RIGHT ||
                        vk == VK_UP || vk == VK_DOWN);
                require(q.at("holdWindow").is_number_unsigned() && q.at("hold").is_number_unsigned() &&
                        q.at("holdStart").is_number_unsigned());
                contact = {reinterpret_cast<HWND>(q.at("holdWindow").get<uint64_t>()),
                           q.at("hold").get<uint64_t>(), q.at("holdStart").get<uint64_t>()};
                require(contact.window && contact.token && contact.started);
                if (!keys.live(contact, peer, pressObserver)) { rejectBeforeSend(true, HoldStopped); return; }
            }
            if (keys.modifierHeld() || (chord.modifier && keys.targetDown(vk))) {
                rejectBeforeSend(true, HostKeyModifier); return;
            }
            hostKey = HostKey{};
#ifndef YIME_TOUCH_FRONTEND_MEMORY_TEST
            if (chord.modifier==VK_CONTROL && vk=='C' && !contact.token) {
                auto watch=std::make_shared<CopyWatch>();
                const bool ready=watch->start(*requestLease,window);
                const auto reason=requestLease->rejection();
                if (lease!=requestLease || phase!=Phase::Reading) return;
                if (reason || !requestLease->active || identity.rejection(q)) {
                    closeAfterWrite=true; rejectBeforeSend(false,"key-rejected","lease-inactive"); return;
                }
                if (keys.modifierHeld() || keys.targetDown(vk)) { rejectBeforeSend(true,HostKeyModifier); return; }
                if (ready) hostKey.watch=std::move(watch);
            }
#endif
            hostKey.hold = contact;
            hostKey.tag = nextHostKeyTag(); hostKey.vk = vk; hostKey.modifier = chord.modifier;
            hostKey.lease = requestLease; hostKey.generation = identity.generation;
            hostKey.deadline = GetTickCount64() + HostKeyWaitMs;
            // The lease was verified just above on this thread. Register, then
            // send at once, so the key waits as briefly as the host allows.
            const auto proof=requestLease->completion;
            hostKey.armed = keys.now();
            phase = Phase::HostKey;
            const ULONG_PTR tag = hostKey.tag;
            if (chord.modifier) {
                const UINT inserted = sendShortcut(chord, tag, keys.insert);
                if (proof && inserted==0) proof->evidence=Completion::Evidence::ZeroInserted;
                if (hostKey.tag!=tag) return;
                if (inserted == 4) { hostKey.trace.inserted=true; return; }
                hostKey = HostKey{};
                if (inserted == 0) { reply(true, "key-not-sent"); return; }
                closeAfterWrite = true; reply(false, "unknown"); return;
            }
            const UINT inserted = keys.send(vk, tag, false);
            if (proof && inserted==0) proof->evidence=Completion::Evidence::ZeroInserted;
            if (inserted == 2) return;
            hostKey = HostKey{};
            if (inserted == 0) { reply(true, "key-not-sent"); return; }
            // Only the press entered the input stream. Release our own key
            // once. An unregistered mark is refused when it is taken.
            keys.send(vk, tag, true);
            closeAfterWrite = true; reply(false, "unknown"); return;
        }
        HoldContact contact;
        if (guarded && q.size()==11) {
            const auto name=q.at("key").get<std::string>();
            require(name=="ArrowLeft" || name=="ArrowRight" || name=="LineUp" ||
                    name=="LineDown" || name=="Backspace" || name=="Delete");
            require(q.at("holdWindow").is_number_unsigned() && q.at("hold").is_number_unsigned() &&
                    q.at("holdStart").is_number_unsigned());
            contact={reinterpret_cast<HWND>(q.at("holdWindow").get<uint64_t>()),
                     q.at("hold").get<uint64_t>(),q.at("holdStart").get<uint64_t>()};
            if (!contact.token || !keys.live(contact,peer,pressObserver)) {
                receipt->refuse();
                reply(true,receipt->result().c_str());return;
            }
        } else require(op == "edit" && q.size() == 8);
        const auto text = q.at("text").get<std::string>();
        auto key = q.at("key").get<std::string>();
        const bool extend = q.at("extend").get<bool>();
        const auto capability=editCapability(text,key,extend);
        if (guarded && capability==EditCapability::Unsupported) {
            receipt->refuse();
            reply(true,receipt->result().c_str()); return;
        }
        require(text.empty() != key.empty());
        std::wstring content;
        if (!text.empty()) { require(!extend); content = wide(text); }
        else {
            require(key == "Enter" || key == "Tab" || key == "Backspace" || key == "Delete" || key == "ArrowLeft" || key == "ArrowRight" || key == "Home" || key == "End" || key == "SelectAll" ||
                lineNavigation(key) || !pairMarks(key).empty() || (guarded && (key=="CopyText" || key=="PasteText")));
            require(!extend || key == "ArrowLeft" || key == "ArrowRight" || key == "Home" || key == "End" ||
                (guarded && (key=="LineUp" || key=="LineDown")));
            // One paragraph mark. A text store may interpret CR and LF as
            // separate breaks. Leave file line-ending conversion to the host.
            if (key == "Enter") content = L"\r";
            if (key == "Tab") content = L"\t";
        }
        diagnosticRequested = true;
        // Host callbacks may reenter listen()/closePipe() and clear or replace
        // the endpoint lease. Observe and complete only this original request.
        requestLease->completed = requestLease->attempted = false; requestLease->outcome = E_PENDING;
        const auto controlled=guarded ? requestLease->completion : nullptr;
        if (controlled) {
            if (controlled->finished() || controlled->right!=Completion::Right::Reserved ||
                !requestLease->active || controlled!=receipt) {
                reply(false,"unverified"); return;
            }
            // Copy mutates the system clipboard. A partial transfer cannot
            // inherit the direct text-store fence.
            controlled->directOnly=capability==EditCapability::DirectRange;
            controlled->right=Completion::Right::Queued;
        }
        auto* edit = new Edit(requestLease, std::move(content), key, extend);
        if (contact.token) edit->hold(contact,peer,pressObserver);
        phase = Phase::Editing;
        HRESULT result = E_FAIL;
        const HRESULT request = requestLease->context->RequestEditSession(client, edit, TF_ES_ASYNCDONTCARE | TF_ES_READWRITE, &result);
        observe(&requestLease->diagnostic, {td::Stage::RequestEditSession, request, true,
            request == S_OK ? static_cast<uint32_t>(result) : 0, request == S_OK, 0,
            TF_ES_ASYNCDONTCARE | TF_ES_READWRITE, requestLease->attempted, requestLease->completed});
        edit->Release();
        if (controlled) {
            controlled->requestReturned=true;
            if (FAILED(request) || result!=TF_S_ASYNC) controlled->refuse();
            if (controlled->right==Completion::Right::Drained) return; // retain actual callback HRESULT
        }
        if (FAILED(request) || (result != TF_S_ASYNC && !requestLease->completed)) {
            requestLease->completed = true;
            requestLease->outcome = FAILED(request) ? request : FAILED(result) ? result : E_UNEXPECTED;
        }
    }
    enum class Receipt { Unknown, Waiting, Delivered };
    Receipt observeCopy() {
        const auto watch=hostKey.watch;
        const auto target=hostKey.lease;
        const auto tag=hostKey.tag;
        if (!watch || !target || hostKey.modifier!=VK_CONTROL || hostKey.vk!='C' || hostKey.hold.token)
            return Receipt::Unknown;
        auto& state=*watch->state;
        auto& trace=hostKey.trace;
        auto valid=[&]() {
            DWORD owner=0;
            const auto number=GetClipboardSequenceNumber();
            GetWindowThreadProcessId(GetClipboardOwner(),&owner);
            return phase==Phase::HostKey && tag==hostKey.tag && hostKey.down && hostKey.up &&
                hostKey.decision==HostKey::Decision::Pending && !hostKey.why && !hostKey.uncertain &&
                !hostKey.checking && !hostKey.downEaten && trace.eligible(number,owner==GetCurrentProcessId()) &&
                number==GetClipboardSequenceNumber() && lease==target && target->active &&
                identity.generation==hostKey.generation && !target->checkTarget(target->foreground()) &&
                state.sameFocus() && state.status!=CopyState::Revoked;
        };
        if (!trace.since) {
            trace.after=GetClipboardSequenceNumber();
            if (!trace.after || !valid()) return Receipt::Unknown;
            trace.since=keys.now();
            HRESULT result=E_FAIL;
            const auto hr=target->context->RequestEditSession(client,watch->probe.Get(),TF_ES_ASYNC|TF_ES_READ,&result);
            if (FAILED(hr) || (result!=TF_S_ASYNC && result!=S_OK)) return Receipt::Unknown;
            if (state.read==CopyState::Pending && !SetEvent(state.pending)) return Receipt::Unknown;
        }
        // Never wait on the host thread. An edit callback wakes us, and the
        // ordinary endpoint timer also rejects a missing or late completion.
        auto prior=state.status.load();
        if (!valid() || !trace.timely(keys.now(),keys.frequency)) return Receipt::Unknown;
        if (state.read==CopyState::Pending) return Receipt::Waiting;
        if (state.read!=CopyState::Nonempty || prior==CopyState::Revoked ||
            !trace.timely(keys.now(),keys.frequency) ||
            !state.status.compare_exchange_strong(prior,CopyState::Accepted)) return Receipt::Unknown;
        return Receipt::Delivered;
    }
    bool ticking=false;
    void tick() noexcept {
        if (ticking) return;
        ticking=true;
        struct Reset { bool& flag; ~Reset(){flag=false;} } reset{ticking};
        try {
            if (pipe == INVALID_HANDLE_VALUE
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
                && !memoryOnly
#endif
                ) return;
            const auto observedLease = lease;
            if (observedLease && observedLease->active) {
                const char* why = observedLease->rejection();
                if (lease != observedLease) return;
                if (why) {
                    // Observe this existing poll only on rejection; successful idle
                    // polls must not consume the finite edit-diagnostic budget.
                    if (phase == Phase::Editing) observedLease->diagnostic.emit({td::Stage::Lease,
                        S_OK, false, 0, 0, 0, identity.generation, 0, diagnosticRejection(why)});
                    invalidate();
                }
            }
            if (peer && WaitForSingleObject(peer, 0) != WAIT_TIMEOUT) { listen(); return; }
            if (deadline && GetTickCount64() > deadline) {
                if (diagnosticEdit && lease) lease->diagnostic.emit({td::Stage::Timeout,
                    diagnosticRequested ? lease->outcome : E_PENDING, diagnosticRequested && lease->completed,
                    0, 0, 0, 0, diagnosticRequested && lease->attempted, diagnosticRequested && lease->completed});
                listen(); return;
            }
            if (phase == Phase::Editing) {
                if (!lease || !lease->completed) return;
                const bool ok = lease->active && lease->outcome == S_OK;
                const auto proof=lease->completion;
                if (proof && proof->guarded) {
                    // Seal this callback before replying. Both the one-shot
                    // guard and the captured completion fence a late invocation.
                    if (proof->right==Completion::Right::Executing || !proof->requestReturned) return;
                    proof->publish();
                    closeAfterWrite=!lease->active || !proof->finished();
                    reply(proof->finished(),proof->result().c_str()); return;
                }
                // A completed but never-attempted edit can be classified as a
                // known no-op only after revoking its lease. A delayed callback
                // must not obtain permission after we issue this receipt.
                if (!ok && !lease->attempted) {
                    closeAfterWrite = true;
                    invalidate();
                    reply(false, "edit-not-sent"); return;
                }
                closeAfterWrite = !ok;
                const char* success = "applied";
                if (lease->noOp == Lease::NoOp::DeleteBoundary) success = "delete-boundary";
                if (lease->noOp == Lease::NoOp::NavigationLimit) success = "navigation-limit";
                reply(ok, ok ? success : "unknown"); return;
            }
            if (phase == Phase::HostKey) {
                if (!hostKey.up && GetTickCount64() <= hostKey.deadline) return;
                const auto tag=hostKey.tag;
                const auto copyResult=hostKey.decision==HostKey::Decision::Pending && hostKey.watch ?
                    observeCopy() : Receipt::Unknown;
                if (phase!=Phase::HostKey || hostKey.tag!=tag || copyResult==Receipt::Waiting) return;
                const HostKey key = hostKey;
                hostKey = HostKey{};
                // Delivered means this thread took the press and let it through.
                // What the application does with the key is its own behaviour.
                if (copyResult==Receipt::Delivered || (key.decision == HostKey::Decision::Allow && key.down)) { reply(true, "delivered"); return; }
                if (key.decision == HostKey::Decision::Veto && key.downEaten && !key.uncertain) {
                    if (key.lease && key.lease->completion && !key.modifier)
                        key.lease->completion->evidence=Completion::Evidence::BeforeDispatch;
                    if (key.why == HostKeyExpired || key.why == HostKeyModifier || key.why == HoldStopped) { reply(true, key.why); return; }
                    closeAfterWrite = true; reply(false, "key-rejected", key.why); return;
                }
                // Never observed here, or observed without the means to stop it.
                closeAfterWrite = true; reply(false, "unknown"); return;
            }
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
            if (memoryOnly) return;
#endif
            if (WaitForSingleObject(io.hEvent, 0) != WAIT_OBJECT_0) return;
            DWORD n = static_cast<DWORD>(io.InternalHigh);
            if (pending) { require(GetOverlappedResult(pipe, &io, &n, FALSE) != FALSE); pending = false; }
            switch (phase) {
            case Phase::Connecting: {
                const char* reason = "peer-process-unavailable";
                deadline = GetTickCount64() + 5000;
                try { peer = authenticate(pipe, reason); }
                catch (...) {
                    // Fixed vocabulary only. No peer path, token, or document
                    // data is disclosed and no request is dispatched.
                    sequence = 1; closeAfterWrite = true;
                    reply(false, "bind-rejected", reason); break;
                }
                read(); break;
            }
            case Phase::Reading:
                if (!deadline) deadline = GetTickCount64() + 5000;
                require(n && input.size() + n <= MaxFrame); input.append(buffer, n);
                if (input.back() == '\n') { require(input.find('\n') == input.size() - 1); deadline = GetTickCount64() + 5000; dispatch(); }
                else { require(input.size() < MaxFrame); read(); }
                break;
            case Phase::Writing:
                require(n == output.size());
                if (closeAfterWrite) listen(); else { deadline = 0; read(); }
                break;
            default: break;
            }
        } catch (...) { closePipe(); try { listen(); } catch (...) { closePipe(); } }
    }
};
TouchFrontendEndpoint::TouchFrontendEndpoint(ITfThreadMgr* manager, TfClientId client,
    REFCLSID clsid, REFGUID profile, bool keyFocused)
    : impl_(std::make_shared<Impl>(manager, client, clsid, profile, keyFocused)) { impl_->start(); }
TouchFrontendEndpoint::~TouchFrontendEndpoint() {
    impl_->eligibility->alive = false;
    impl_->publishTrayFocus();
    impl_->invalidate();
}
void TouchFrontendEndpoint::Invalidate() noexcept { impl_->invalidate(); }
void TouchFrontendEndpoint::RetireDocument(ITfDocumentMgr* document,ITfContext* context) noexcept {
    impl_->retireDocument(document,context);
}
void TouchFrontendEndpoint::SetKeyFocus(bool focused) noexcept {
    impl_->eligibility->keyFocused = focused;
    impl_->publishTrayFocus();
    if (!focused) impl_->invalidate();
}
void TouchFrontendEndpoint::SetThreadFocus(bool focused) noexcept {
    impl_->eligibility->threadFocused = focused;
    impl_->publishTrayFocus();
    impl_->invalidate();
}
bool TouchFrontendEndpoint::OnHostKey(ITfContext* receiver, WPARAM key, bool down) noexcept {
    // A host COM query can reenter Deactivate and delete the endpoint.
    auto keep = impl_;
    return keep->hostKeyEvent(key, down, true, receiver);
}
void TouchFrontendEndpoint::TraceHostKey(WPARAM key, bool down) noexcept {
    auto keep = impl_;
    keep->hostKeyEvent(key, down, false);
}
