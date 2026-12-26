#ifdef YIME_TOUCH_PRODUCT
#include "DedicatedTouchRoute.h"
#endif
#ifdef YIME_TOUCH_FRONTEND
#include "TouchFrontendEndpoint.h"
#endif
#include "TextService.h"

#include <cstdio>
#include <filesystem>
#include <iterator>
#include <new>
#include <utility>

#include "CompositionEditSession.h"
#include "CandidateListUIElement.h"
#include "BrokerEndpoint.h"
#include "DiagnosticPolicy.h"
#include "ExperimentSettings.h"
#include "KeyContract.h"
#include "LanguageBarItem.h"
#include "ModuleState.h"
#include "OutputTransform.h"
#include "YimeTextServiceIds.h"

namespace {

// Fixed stage literals only; opt-in isolated CI probe, never input or identity data.
void ActivationFailureProbe(const char* stage, HRESULT result) noexcept {
#if defined(YIME_TOUCH_PRODUCT) && defined(YIME_TOUCH_ACTIVATION_DIAGNOSTICS)
    std::fprintf(stderr, "{\"stage\":\"activation-probe/%s\",\"kind\":\"hresult\",\"code\":%lu}\n",
                 stage, static_cast<unsigned long>(result));
    std::fflush(stderr);
#else
    (void)stage;
    (void)result;
#endif
}

std::wstring widenUtf8(const std::string& value) {
    if (value.empty()) return {};
    const int length = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, value.data(),
                                           static_cast<int>(value.size()), nullptr, 0);
    if (length <= 0) return {};
    std::wstring result(static_cast<size_t>(length), L'\0');
    if (MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, value.data(),
                            static_cast<int>(value.size()), result.data(), length) != length) {
        return {};
    }
    return result;
}

bool IsSelectionDiagnosticKey(WPARAM key) noexcept {
    return key == VK_RETURN || key == VK_SPACE || key == VK_UP || key == VK_DOWN ||
           (key >= '1' && key <= '9');
}

void RecordSelectionKeyHostResult(bool diagnosticsEnabled, const char* stage, WPARAM key, bool shiftDown,
                                  bool controlDown, bool altDown, bool keyFocused,
                                  bool asciiMode, bool hasComposition, bool contextMatches,
                                  bool canHandle, bool handled, HRESULT editResult,
                                  std::string errorText = {}) noexcept {
    if (!diagnosticsEnabled || !stage || !IsSelectionDiagnosticKey(key)) return;
    for (char& character : errorText) {
        if (character == '\r' || character == '\n' || character == '|') character = '_';
    }
    wchar_t localAppData[MAX_PATH]{};
    const DWORD length = GetEnvironmentVariableW(L"LOCALAPPDATA", localAppData,
                                                  static_cast<DWORD>(std::size(localAppData)));
    if (!length || length >= std::size(localAppData)) return;
    std::error_code directoryError;
    const std::filesystem::path evidence = std::filesystem::path(localAppData) /
        L"YimeCore Experimental Trial" / L"evidence";
    std::filesystem::create_directories(evidence, directoryError);
    if (directoryError) return;
    HANDLE file = CreateFileW((evidence / L"tsf-key-host.log").c_str(), FILE_APPEND_DATA,
                              FILE_SHARE_READ | FILE_SHARE_DELETE,
                              nullptr, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return;
    SYSTEMTIME now{};
    GetSystemTime(&now);
    char line[1024]{};
    const int bytes = std::snprintf(
        line, std::size(line),
        "%04u-%02u-%02uT%02u:%02u:%02u.%03uZ|pid=%lu|tid=%lu|stage=%s|vk=%llu|shift=%d|ctrl=%d|alt=%d|focus=%d|ascii=%d|composition=%d|context=%d|can_handle=%d|handled=%d|edit=0x%08lX|error=%s\r\n",
        now.wYear, now.wMonth, now.wDay, now.wHour, now.wMinute, now.wSecond,
        now.wMilliseconds, static_cast<unsigned long>(GetCurrentProcessId()),
        static_cast<unsigned long>(GetCurrentThreadId()), stage,
        static_cast<unsigned long long>(key), shiftDown ? 1 : 0, controlDown ? 1 : 0,
        altDown ? 1 : 0, keyFocused ? 1 : 0, asciiMode ? 1 : 0,
        hasComposition ? 1 : 0, contextMatches ? 1 : 0, canHandle ? 1 : 0,
        handled ? 1 : 0, static_cast<unsigned long>(editResult), errorText.c_str());
    LARGE_INTEGER currentSize{};
    if (bytes > 0 && static_cast<size_t>(bytes) < std::size(line) &&
        GetFileSizeEx(file, &currentSize) && currentSize.QuadPart >= 0 &&
        yime::experiment::SelectionKeyDiagnosticCanAppend(
            static_cast<std::uint64_t>(currentSize.QuadPart), static_cast<size_t>(bytes))) {
        DWORD written = 0;
        WriteFile(file, line, static_cast<DWORD>(bytes), &written, nullptr);
    }
    CloseHandle(file);
}

void RecordLanguageBarHostResult(HRESULT managerResult, HRESULT addResult,
                                 HRESULT statusResult, DWORD managerStatus) noexcept {
    wchar_t localAppData[MAX_PATH]{};
    const DWORD length = GetEnvironmentVariableW(L"LOCALAPPDATA", localAppData,
                                                  static_cast<DWORD>(std::size(localAppData)));
    if (!length || length >= std::size(localAppData)) return;
    std::error_code error;
    const std::filesystem::path evidence = std::filesystem::path(localAppData) /
        L"YimeCore Experimental Trial" / L"evidence";
    std::filesystem::create_directories(evidence, error);
    if (error) return;
    HANDLE file = CreateFileW((evidence / L"language-bar-host.log").c_str(), FILE_APPEND_DATA,
                              FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                              nullptr, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return;
    char line[256]{};
    const int bytes = std::snprintf(
        line, std::size(line),
        "pid=%lu architecture_bits=%zu manager_hresult=0x%08lX add_hresult=0x%08lX status_hresult=0x%08lX manager_status=0x%08lX\r\n",
        GetCurrentProcessId(), sizeof(void*) * 8,
        static_cast<unsigned long>(managerResult), static_cast<unsigned long>(addResult),
        static_cast<unsigned long>(statusResult), static_cast<unsigned long>(managerStatus));
    if (bytes > 0) {
        DWORD written = 0;
        WriteFile(file, line, static_cast<DWORD>(bytes), &written, nullptr);
    }
    CloseHandle(file);
}

class TextExtentEditSession final : public ITfEditSession {
public:
    TextExtentEditSession(ITfContext* context, ITfComposition* composition,
                          RECT* rectangle, bool* valid) noexcept
        : context_(context), composition_(composition), rectangle_(rectangle), valid_(valid) {
        context_->AddRef();
        if (composition_) composition_->AddRef();
    }

    STDMETHODIMP QueryInterface(REFIID iid, void** object) override {
        if (!object) return E_POINTER;
        *object = nullptr;
        if (!IsEqualIID(iid, IID_IUnknown) && !IsEqualIID(iid, __uuidof(ITfEditSession))) {
            return E_NOINTERFACE;
        }
        *object = static_cast<ITfEditSession*>(this);
        AddRef();
        return S_OK;
    }

    STDMETHODIMP_(ULONG) AddRef() override { return ++references_; }

    STDMETHODIMP_(ULONG) Release() override {
        const ULONG remaining = --references_;
        if (!remaining) delete this;
        return remaining;
    }

    STDMETHODIMP DoEditSession(TfEditCookie cookie) override {
        ITfRange* range = nullptr;
        if (composition_) {
            composition_->GetRange(&range);
        } else {
            TF_SELECTION selection{};
            ULONG fetched = 0;
            if (SUCCEEDED(context_->GetSelection(cookie, TF_DEFAULT_SELECTION, 1,
                                                 &selection, &fetched)) &&
                fetched == 1) {
                range = selection.range;
            }
        }
        ITfContextView* view = nullptr;
        BOOL clipped = FALSE;
        if (range && SUCCEEDED(context_->GetActiveView(&view)) &&
            SUCCEEDED(view->GetTextExt(cookie, range, rectangle_, &clipped))) {
            *valid_ = true;
        }
        if (view) view->Release();
        if (range) range->Release();
        return S_OK;
    }

private:
    ~TextExtentEditSession() {
        if (composition_) composition_->Release();
        context_->Release();
    }

    std::atomic<ULONG> references_{1};
    ITfContext* context_;
    ITfComposition* composition_;
    RECT* rectangle_;
    bool* valid_;
};

bool TryGetTextExtentAnchor(ITfContext* context, TfClientId clientId,
                            ITfComposition* composition, RECT* rectangle) noexcept {
    if (!context || clientId == TF_CLIENTID_NULL || !rectangle) return false;
    bool valid = false;
    auto* session = new (std::nothrow)
        TextExtentEditSession(context, composition, rectangle, &valid);
    if (!session) return false;
    HRESULT sessionResult = E_FAIL;
    const HRESULT request = context->RequestEditSession(
        clientId, session, TF_ES_SYNC | TF_ES_READ, &sessionResult);
    session->Release();
    return SUCCEEDED(request) && SUCCEEDED(sessionResult) && valid;
}

HWND candidateOwnerAndFallbackAnchor(ITfContext* context, RECT* anchor) noexcept {
    if (!anchor) return nullptr;
    *anchor = {0, 0, 1, 20};
    HWND owner = nullptr;
    ITfContextView* view = nullptr;
    if (context && SUCCEEDED(context->GetActiveView(&view))) {
        view->GetWnd(&owner);
        view->Release();
    }
    if (owner) {
        GUITHREADINFO information{};
        information.cbSize = sizeof(information);
        const DWORD thread = GetWindowThreadProcessId(owner, nullptr);
        if (GetGUIThreadInfo(thread, &information) && information.hwndCaret) {
            *anchor = information.rcCaret;
            POINT topLeft{anchor->left, anchor->top};
            POINT bottomRight{anchor->right, anchor->bottom};
            ClientToScreen(information.hwndCaret, &topLeft);
            ClientToScreen(information.hwndCaret, &bottomRight);
            *anchor = {topLeft.x, topLeft.y, bottomRight.x, bottomRight.y};
            return owner;
        }
        POINT origin{8, 24};
        ClientToScreen(owner, &origin);
        *anchor = {origin.x, origin.y, origin.x + 1, origin.y + 20};
        return owner;
    }
    POINT cursor{};
    if (GetCursorPos(&cursor)) *anchor = {cursor.x, cursor.y, cursor.x + 1, cursor.y + 20};
    return nullptr;
}

}  // namespace

YimeTextService::YimeTextService() noexcept {
    YimeModuleAddRef();
    candidatePopup_.SetSelectionHandler(CandidatePopupSelection, this);
    candidatePopup_.SetForgetHandler(CandidatePopupForget, this);
    candidatePopup_.SetSentenceHandler(CandidatePopupSentenceSelection, this);
    candidatePopup_.SetSegmentHandler(CandidatePopupSegmentSelection, this);
    candidatePopup_.SetSegmentExpandHandler(CandidatePopupSegmentExpansion, this);
}

YimeTextService::~YimeTextService() {
    Deactivate();
    YimeModuleRelease();
}

STDMETHODIMP YimeTextService::QueryInterface(REFIID iid, void** object) {
    if (!object) return E_POINTER;
    *object = nullptr;
    if (IsEqualIID(iid, IID_IUnknown) || IsEqualIID(iid, __uuidof(ITfTextInputProcessor)) ||
        IsEqualIID(iid, __uuidof(ITfTextInputProcessorEx))) {
        *object = static_cast<ITfTextInputProcessorEx*>(this);
    } else if (IsEqualIID(iid, __uuidof(ITfKeyEventSink))) {
        *object = static_cast<ITfKeyEventSink*>(this);
    } else if (IsEqualIID(iid, __uuidof(ITfCompositionSink))) {
        *object = static_cast<ITfCompositionSink*>(this);
    } else if (IsEqualIID(iid, __uuidof(ITfThreadMgrEventSink))) {
        *object = static_cast<ITfThreadMgrEventSink*>(this);
#ifdef YIME_TOUCH_FRONTEND
    } else if (IsEqualIID(iid, __uuidof(ITfThreadFocusSink))) {
        *object = static_cast<ITfThreadFocusSink*>(this);
    } else if (IsEqualIID(iid, __uuidof(ITfKeyTraceEventSink))) {
        *object = static_cast<ITfKeyTraceEventSink*>(this);
#endif
#ifdef YIME_TOUCH_PRODUCT
    } else if(IsEqualIID(iid,__uuidof(IDedicatedTouchService))) {
        *object=static_cast<IDedicatedTouchService*>(this);
    } else if(IsEqualIID(iid,__uuidof(ITfFunctionProvider))) {
        *object=static_cast<ITfFunctionProvider*>(this);
#endif
    } else {
        return E_NOINTERFACE;
    }
    AddRef();
    return S_OK;
}

STDMETHODIMP_(ULONG) YimeTextService::AddRef() { return ++references_; }

STDMETHODIMP_(ULONG) YimeTextService::Release() {
    const ULONG remaining = --references_;
    if (remaining == 0) delete this;
    return remaining;
}

STDMETHODIMP YimeTextService::Activate(ITfThreadMgr* threadManager, TfClientId clientId) {
    return ActivateEx(threadManager, clientId, 0);
}

STDMETHODIMP YimeTextService::ActivateEx(ITfThreadMgr* threadManager, TfClientId clientId, DWORD flags) {
    if (!threadManager) { ActivationFailureProbe("null-manager", E_INVALIDARG); return E_INVALIDARG; }
    if (clientId == TF_CLIENTID_NULL) { ActivationFailureProbe("null-client", E_INVALIDARG); return E_INVALIDARG; }
    if (threadManager_) { ActivationFailureProbe("already-active", TF_E_ALREADY_EXISTS); return TF_E_ALREADY_EXISTS; }
    threadManager_ = threadManager;
    threadManager_->AddRef();
    clientId_ = clientId;
    activationFlags_ = flags;
    keyEventFocused_ = true;
#ifdef YIME_TOUCH_PRODUCT
    dedicatedThread_=GetCurrentThreadId();
#endif
    selectionKeyDiagnosticsEnabled_ = yime::experiment::SelectionKeyDiagnosticsEnabled();
    HRESULT result = S_OK;
    const bool directTest = GetEnvironmentVariableW(L"YIME_TEXTSERVICE_EXPERIMENT_DIRECT_TEST", nullptr, 0) > 0;
    if (!directTest) {
        ITfKeystrokeMgr* keystrokes = nullptr;
        result = threadManager_->QueryInterface(__uuidof(ITfKeystrokeMgr), reinterpret_cast<void**>(&keystrokes));
        if (SUCCEEDED(result)) {
            result = keystrokes->AdviseKeyEventSink(clientId_, this, TRUE);
            keySinkAdvised_ = SUCCEEDED(result);
            keystrokes->Release();
            if (FAILED(result)) ActivationFailureProbe("advise-key-event-sink", result);
        } else {
            ActivationFailureProbe("query-keystroke-manager", result);
        }
    }
    if (FAILED(result)) {
        Deactivate();
        return result;
    }
    ITfSource* source = nullptr;
    if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfSource), reinterpret_cast<void**>(&source)))) {
        threadEventSinkAdvised_ = source->AdviseSink(
            __uuidof(ITfThreadMgrEventSink), static_cast<ITfThreadMgrEventSink*>(this),
            &threadEventSinkCookie_) == S_OK;
        source->Release();
    }
#ifdef YIME_TOUCH_PRODUCT
    // Dedicated context generations rely on real TSF document/context events.
    // Do not activate this route without its revocation observer.
    if(!threadEventSinkAdvised_){ActivationFailureProbe("thread-observer", E_FAIL);Deactivate();return E_FAIL;}
    // The registered host must obtain the instance Windows activated. Creating
    // another class-factory instance and passing the application's client ID is
    // not that activation. Publish only this thread's active dedicated route.
    ITfSourceSingle* single = nullptr;
    result = threadManager_->QueryInterface(__uuidof(ITfSourceSingle), reinterpret_cast<void**>(&single));
    if (SUCCEEDED(result)) {
        result = single->AdviseSingleSink(clientId_, __uuidof(ITfFunctionProvider),
            static_cast<ITfFunctionProvider*>(this));
        single->Release();
    }
    dedicatedProviderAdvised_ = result == S_OK;
    if (!dedicatedProviderAdvised_) {
        if (SUCCEEDED(result)) result = E_FAIL;
        ActivationFailureProbe("function-provider", result);
        Deactivate();
        return result;
    }
#endif
#ifndef YIME_TOUCH_PRODUCT
    AddLanguageBar();
    std::string ignoredError;
    surface_.Connect(yime::experiment::ResolveBrokerPipeName(), 2000, &ignoredError);
#endif
#ifdef YIME_TOUCH_FRONTEND
    source = nullptr;
    result = threadManager_->QueryInterface(__uuidof(ITfSource), reinterpret_cast<void**>(&source));
    if (SUCCEEDED(result)) {
        result = source->AdviseSink(__uuidof(ITfThreadFocusSink),
            static_cast<ITfThreadFocusSink*>(this), &threadFocusSinkCookie_);
        // A second observer of our own edit keys. It cannot stop a key, so a
        // host without it only reports more actions as unknown.
        if (result == S_OK && source->AdviseSink(__uuidof(ITfKeyTraceEventSink),
                static_cast<ITfKeyTraceEventSink*>(this), &keyTraceSinkCookie_) != S_OK)
            keyTraceSinkCookie_ = TF_INVALID_COOKIE;
        source->Release();
    }
    if (result != S_OK) { Deactivate(); return FAILED(result) ? result : E_FAIL; }
    try { touchFrontend_ = new TouchFrontendEndpoint(threadManager_, clientId_,
        CLSID_YimeTextServiceExperiment, GUID_YimeTextServiceExperimentProfile, keyEventFocused_); }
    catch (...) { Deactivate(); return E_FAIL; }
#endif
#if defined(YIME_TOUCH_PRODUCT) && defined(YIME_TOUCH_REGISTRATION_PROBE)
    // Only the isolated registration-gate build emits this fixed success marker.
    std::fputs("{\"stage\":\"registered-probe/actual-activate-success\",\"kind\":\"marker\",\"code\":0}\n", stderr);
    std::fflush(stderr);
#endif
    return S_OK;
}

STDMETHODIMP YimeTextService::Deactivate() {
    ++physicalEpoch_;
#ifdef YIME_TOUCH_FRONTEND
    delete touchFrontend_; touchFrontend_ = nullptr;
    if (threadManager_ && (threadFocusSinkCookie_ != TF_INVALID_COOKIE || keyTraceSinkCookie_ != TF_INVALID_COOKIE)) {
        ITfSource* source = nullptr;
        if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfSource), reinterpret_cast<void**>(&source)))) {
            if (threadFocusSinkCookie_ != TF_INVALID_COOKIE) source->UnadviseSink(threadFocusSinkCookie_);
            if (keyTraceSinkCookie_ != TF_INVALID_COOKIE) source->UnadviseSink(keyTraceSinkCookie_);
            source->Release();
        }
    }
    threadFocusSinkCookie_ = keyTraceSinkCookie_ = TF_INVALID_COOKIE;
#endif
#ifdef YIME_TOUCH_PRODUCT
    // Revoke lookup before releasing callbacks. A host may retain the provider;
    // GetFunction must reject that retained object after deactivation.
    const bool removeProvider = dedicatedProviderAdvised_;
    dedicatedProviderAdvised_ = false;
    if (threadManager_ && removeProvider) {
        ITfSourceSingle* single = nullptr;
        if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfSourceSingle), reinterpret_cast<void**>(&single)))) {
            single->UnadviseSingleSink(clientId_, __uuidof(ITfFunctionProvider));
            single->Release();
        }
    }
    if(dedicated_){dedicated_->Disconnect();dedicated_->Release();dedicated_=nullptr;}
#endif
    if (!threadManager_) return S_OK;
    shiftTap_.Reset();
    if (keySinkAdvised_) {
        ITfKeystrokeMgr* keystrokes = nullptr;
        if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfKeystrokeMgr), reinterpret_cast<void**>(&keystrokes)))) {
            keystrokes->UnadviseKeyEventSink(clientId_);
            keystrokes->Release();
        }
    }
    keySinkAdvised_ = false;
    if (threadEventSinkAdvised_) {
        ITfSource* source = nullptr;
        if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfSource), reinterpret_cast<void**>(&source)))) {
            source->UnadviseSink(threadEventSinkCookie_);
            source->Release();
        }
    }
    threadEventSinkAdvised_ = false;
    threadEventSinkCookie_ = TF_INVALID_COOKIE;
    RemoveLanguageBar();
    CancelPunctuationPalette(false);
    EndCandidateUI();
    surface_.Close();
    if (composition_) {
		// Releasing our COM reference does not terminate the document's TSF
		// composition. Explicitly notify the context while the sink and service
		// are still alive, so hosts do not retain an orphaned composition after
		// profile deactivation.
		ITfComposition* active = composition_;
		active->AddRef();
		ITfContextOwnerCompositionServices* owner = nullptr;
		ITfCompositionView* view = nullptr;
		if (compositionContext_ && SUCCEEDED(compositionContext_->QueryInterface(
				__uuidof(ITfContextOwnerCompositionServices),
				reinterpret_cast<void**>(&owner))) &&
			SUCCEEDED(active->QueryInterface(__uuidof(ITfCompositionView),
				reinterpret_cast<void**>(&view)))) {
			// Deactivation cancels, unlike an already-confirmed commit.
			plannedCompositionTermination_ = false;
			owner->TerminateComposition(view);
		}
		if (view) view->Release();
		if (owner) owner->Release();
		if (composition_ == active) {
			composition_->Release();
			composition_ = nullptr;
		}
		active->Release();
    }
    ForgetCompositionContext();
    focusCancellationPending_ = nullptr;
    activationFlags_ = 0;
    selectionKeyDiagnosticsEnabled_ = false;
    clientId_ = TF_CLIENTID_NULL;
    keyEventFocused_ = false;
    compositionDocumentFocused_ = true;
    threadManager_->Release();
    threadManager_ = nullptr;
    return S_OK;
}

#ifdef YIME_TOUCH_PRODUCT
STDMETHODIMP YimeTextService::GetType(GUID* type) {
    if (!type) return E_POINTER;
    *type = CLSID_YimeTextServiceExperiment;
    return S_OK;
}

STDMETHODIMP YimeTextService::GetDescription(BSTR* description) {
    if (!description) return E_POINTER;
    *description = SysAllocString(L"Yime 18u dedicated route");
    return *description ? S_OK : E_OUTOFMEMORY;
}

STDMETHODIMP YimeTextService::GetFunction(REFGUID function, REFIID iid, IUnknown** object) {
    if (!object) return E_POINTER;
    *object = nullptr;
    if (!threadManager_ || !dedicatedProviderAdvised_) return TF_E_DISCONNECTED;
    if (GetCurrentThreadId() != dedicatedThread_) return RPC_E_WRONG_THREAD;
    if (!IsEqualGUID(function, GUID_NULL) || !IsEqualIID(iid, __uuidof(IDedicatedTouchService))) return E_NOINTERFACE;
    *object = static_cast<IDedicatedTouchService*>(this);
    AddRef();
    return S_OK;
}
#endif

STDMETHODIMP YimeTextService::OnSetFocus(BOOL foreground) {
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_) touchFrontend_->SetKeyFocus(foreground != FALSE);
#endif
#ifdef YIME_TOUCH_PRODUCT
    if(!foreground && dedicated_)dedicated_->Disconnect();
#endif
    keyEventFocused_ = foreground != FALSE;
    if (!keyEventFocused_) {
        ++physicalEpoch_;
        shiftTap_.Reset();
        CancelPunctuationPalette(false);
        CancelUnconfirmedComposition();
    }
    if (keyEventFocused_ && compositionDocument_ && threadManager_) {
        ITfDocumentMgr* focus = nullptr;
        compositionDocumentFocused_ = SUCCEEDED(threadManager_->GetFocus(&focus)) &&
                                      focus == compositionDocument_;
        if (focus) focus->Release();
    }
    ShowCandidateUI(CanAcceptKeys() && compositionDocumentFocused_);
    return S_OK;
}

STDMETHODIMP YimeTextService::OnInitDocumentMgr(ITfDocumentMgr*) { return S_OK; }

#ifdef YIME_TOUCH_FRONTEND
STDMETHODIMP YimeTextService::OnSetThreadFocus() {
    // A returning thread must acquire a new lease, never resurrect old input.
    if (touchFrontend_) touchFrontend_->SetThreadFocus(true);
    return S_OK;
}
STDMETHODIMP YimeTextService::OnKillThreadFocus() {
    if (touchFrontend_) touchFrontend_->SetThreadFocus(false);
    return S_OK;
}
STDMETHODIMP YimeTextService::OnKeyTraceDown(WPARAM wParam, LPARAM) {
    if (touchFrontend_) touchFrontend_->TraceHostKey(wParam, true);
    return S_OK;
}
STDMETHODIMP YimeTextService::OnKeyTraceUp(WPARAM wParam, LPARAM) {
    if (touchFrontend_) touchFrontend_->TraceHostKey(wParam, false);
    return S_OK;
}
#endif

STDMETHODIMP YimeTextService::OnUninitDocumentMgr(ITfDocumentMgr* document) {
    ++physicalEpoch_;
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_) touchFrontend_->RetireDocument(document,nullptr);
#endif
#ifdef YIME_TOUCH_PRODUCT
    if(dedicated_)dedicated_->Disconnect();
#endif
    bool punctuationDocumentClosing = false;
    if (document && punctuationPalette_.IsActive() && punctuationContext_) {
        ITfDocumentMgr* punctuationDocument = nullptr;
        punctuationDocumentClosing =
            SUCCEEDED(punctuationContext_->GetDocumentMgr(&punctuationDocument)) &&
            punctuationDocument == document;
        if (punctuationDocument) punctuationDocument->Release();
    }
    if (punctuationDocumentClosing) CancelPunctuationPalette(false);
    if (document && document == compositionDocument_) {
        compositionDocumentFocused_ = false;
        CancelPunctuationPalette(false);
        ShowCandidateUI(false);
    }
    return S_OK;
}

STDMETHODIMP YimeTextService::OnSetFocus(ITfDocumentMgr* focus, ITfDocumentMgr*) {
    ++physicalEpoch_;
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_) touchFrontend_->Invalidate();
#endif
#ifdef YIME_TOUCH_PRODUCT
    if(dedicated_)dedicated_->FocusChanged(focus);
#endif
    shiftTap_.Reset();
    compositionDocumentFocused_ = !compositionDocument_ || focus == compositionDocument_;
    if (!compositionDocumentFocused_) CancelUnconfirmedComposition();
    if (punctuationPalette_.IsActive() && punctuationContext_) {
        ITfDocumentMgr* punctuationDocument = nullptr;
        const bool punctuationFocused = SUCCEEDED(punctuationContext_->GetDocumentMgr(&punctuationDocument)) &&
                                        punctuationDocument == focus;
        if (punctuationDocument) punctuationDocument->Release();
        if (!punctuationFocused) CancelPunctuationPalette();
    }
    ShowCandidateUI(CanAcceptKeys() && compositionDocumentFocused_);
    return S_OK;
}

STDMETHODIMP YimeTextService::OnPushContext([[maybe_unused]] ITfContext* context) {
    ++physicalEpoch_;
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_) touchFrontend_->Invalidate();
#endif
#ifdef YIME_TOUCH_PRODUCT
    if(dedicated_)dedicated_->ContextChanged(context);
#endif
    return S_OK;
}

STDMETHODIMP YimeTextService::OnPopContext(ITfContext* context) {
    ++physicalEpoch_;
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_) touchFrontend_->RetireDocument(nullptr,context);
#endif
#ifdef YIME_TOUCH_PRODUCT
    if(dedicated_)dedicated_->Disconnect();
#endif
    if (context && context == punctuationContext_) CancelPunctuationPalette(false);
    return S_OK;
}

bool YimeTextService::CanAcceptKeys() const noexcept {
    return keyEventFocused_;
}

bool YimeTextService::ShouldHandleCompositionKeys() noexcept {
    // A state change never migrates or abandons a live composition. English
    // pass-through begins as soon as that composition reaches its idle state.
    return CanAcceptKeys() && (!experimentSettings_.Get().asciiMode || composition_ != nullptr);
}

bool YimeTextService::ContextMatchesComposition(ITfContext* context) const noexcept {
    return !composition_ || !compositionContext_ || compositionContext_ == context;
}

HRESULT YimeTextService::SetKeyDecision(ITfContext* context, WPARAM virtualKey, BOOL* eaten) noexcept {
#ifdef YIME_TOUCH_PRODUCT
    if(!eaten)return E_POINTER;*eaten=FALSE;
#ifdef YIME_TOUCH_FRONTEND
    // Only this product's own edit key may be withheld. Every other key passes.
    if (touchFrontend_ && touchFrontend_->OnHostKey(context, virtualKey, true)) *eaten = TRUE;
#endif
    return S_OK;
#endif
    if (!eaten) return E_POINTER;
    *eaten = FALSE;
    try {
        if (virtualKey == VK_SHIFT || virtualKey == VK_LSHIFT || virtualKey == VK_RSHIFT) {
            *eaten = context && CanAcceptKeys() ? TRUE : FALSE;
            return S_OK;
        }
        const bool shiftDown = (GetKeyState(VK_SHIFT) & 0x8000) != 0;
        const bool controlDown = (GetKeyState(VK_CONTROL) & 0x8000) != 0;
        const bool altDown = (GetKeyState(VK_MENU) & 0x8000) != 0;
        if (punctuationPalette_.IsActive()) {
            if (context != punctuationContext_) return S_OK;
            const auto punctuation = punctuationPalette_.Preview(
                virtualKey, shiftDown, controlDown, altDown);
            if (punctuation.route == yime::experiment::PunctuationRoute::Reclassify) {
                const bool modeAllows = ShouldHandleCompositionKeys();
                const bool contextMatches = ContextMatchesComposition(context);
                const bool canHandle = modeAllows && contextMatches &&
                    surface_.CanHandle(virtualKey, shiftDown, controlDown, altDown);
                *eaten = context && canHandle ? TRUE : FALSE;
            } else if (punctuation.route != yime::experiment::PunctuationRoute::Unrelated) {
                *eaten = context && CanAcceptKeys() ? TRUE : FALSE;
            }
            return S_OK;
        }
        std::string directCommit;
        if (!controlDown && !altDown && !composition_ &&
            yime::experiment::TryDirectOutputKey(virtualKey, shiftDown,
                                                  experimentSettings_.Get(), &directCommit)) {
            *eaten = context && CanAcceptKeys() ? TRUE : FALSE;
            return S_OK;
        }
        const bool modeAllows = ShouldHandleCompositionKeys();
        const bool contextMatches = ContextMatchesComposition(context);
        if (!controlDown && !altDown && shiftDown && virtualKey == VK_OEM_5 &&
            !experimentSettings_.Get().asciiMode) {
            std::string target;
            const bool canOpen = !composition_ || surface_.CaptureCommitTarget(&target);
            *eaten = context && modeAllows && contextMatches && canOpen ? TRUE : FALSE;
            return S_OK;
        }
        const bool canHandle = modeAllows && contextMatches &&
            surface_.CanHandle(virtualKey, shiftDown, controlDown, altDown);
        *eaten = context && canHandle ? TRUE : FALSE;
        RecordSelectionKeyHostResult(
            selectionKeyDiagnosticsEnabled_, "test", virtualKey, shiftDown, controlDown, altDown, CanAcceptKeys(),
            experimentSettings_.Get().asciiMode, composition_ != nullptr, contextMatches,
            canHandle, *eaten == TRUE, S_OK);
    } catch (...) {
        CancelPunctuationPalette(false);
        surface_.DisconnectForRecovery();
    }
    return S_OK;
}

STDMETHODIMP YimeTextService::OnTestKeyDown(ITfContext* context, WPARAM wParam, LPARAM, BOOL* eaten) {
    // TSF does not follow a declined test callback with OnKeyDown. Observe
    // every non-Shift key here so Shift+host-pass-through chords cannot be
    // mistaken for a standalone Shift tap when Shift is released.
    if (wParam != VK_SHIFT && wParam != VK_LSHIFT && wParam != VK_RSHIFT) {
        shiftTap_.Reset();
    }
    return SetKeyDecision(context, wParam, eaten);
}

STDMETHODIMP YimeTextService::OnKeyDown(ITfContext* context, WPARAM wParam, LPARAM, BOOL* eaten) {
#ifdef YIME_TOUCH_PRODUCT
    if(!eaten)return E_POINTER;*eaten=FALSE;
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_ && touchFrontend_->OnHostKey(context, wParam, true)) *eaten = TRUE;
#endif
    return S_OK;
#endif
    if (!eaten) return E_POINTER;
    *eaten = FALSE;
    if (wParam == VK_SHIFT || wParam == VK_LSHIFT || wParam == VK_RSHIFT) {
        if (context && CanAcceptKeys()) {
            shiftTap_.OnKeyDown(wParam);
            *eaten = TRUE;
        }
        return S_OK;
    }
    shiftTap_.OnKeyDown(wParam);
    if (!context || !CanAcceptKeys()) {
        RecordSelectionKeyHostResult(selectionKeyDiagnosticsEnabled_, "down-no-focus", wParam, false, false, false,
                                     CanAcceptKeys(), experimentSettings_.Get().asciiMode,
                                     composition_ != nullptr, false, false, false, S_OK);
        return S_OK;
    }
    try {
        const bool shiftDown = (GetKeyState(VK_SHIFT) & 0x8000) != 0;
        const bool controlDown = (GetKeyState(VK_CONTROL) & 0x8000) != 0;
        const bool altDown = (GetKeyState(VK_MENU) & 0x8000) != 0;
        if (punctuationPalette_.IsActive()) {
            if (context != punctuationContext_) return S_OK;
            const auto punctuation = punctuationPalette_.Preview(
                wParam, shiftDown, controlDown, altDown);
            if (punctuation.route == yime::experiment::PunctuationRoute::Cancel) {
                CancelPunctuationPalette();
                *eaten = TRUE;
                return S_OK;
            }
            if (punctuation.route == yime::experiment::PunctuationRoute::PreviousPage ||
                punctuation.route == yime::experiment::PunctuationRoute::NextPage ||
                punctuation.route == yime::experiment::PunctuationRoute::PreviousCandidate ||
                punctuation.route == yime::experiment::PunctuationRoute::NextCandidate) {
                punctuationPalette_.ApplyNavigation(punctuation);
                UpdatePunctuationUI(context);
                *eaten = TRUE;
                return S_OK;
            }
            if (punctuation.route == yime::experiment::PunctuationRoute::SelectCurrent ||
                punctuation.route == yime::experiment::PunctuationRoute::SelectOrdinal ||
                punctuation.route == yime::experiment::PunctuationRoute::DirectCommit) {
                std::string commit;
                if (punctuationPalette_.Resolve(punctuation, &commit) &&
                    CommitPunctuation(context, commit)) {
                    *eaten = TRUE;
                }
                return S_OK;
            }
            if (punctuation.route == yime::experiment::PunctuationRoute::Reclassify) {
                CancelPunctuationPalette();
            } else {
                return S_OK;
            }
        }
        std::string directCommit;
        if (!controlDown && !altDown && !composition_ &&
            yime::experiment::TryDirectOutputKey(wParam, shiftDown,
                                                  experimentSettings_.Get(), &directCommit)) {
            yime::experiment::BrokerUpdate direct;
            direct.commit = std::move(directCommit);
            yime::experiment::PhysicalEditResult physical;
            const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
                context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
                &plannedCompositionTermination_, direct, nullptr, nullptr, false, nullptr, nullptr,
                nullptr, &physicalEpoch_, &physical);
            if (physical.consume(edit)) *eaten = TRUE;
            return S_OK;
        }
        const bool modeAllows = ShouldHandleCompositionKeys();
        const bool contextMatches = ContextMatchesComposition(context);
        if (!controlDown && !altDown && shiftDown && wParam == VK_OEM_5 &&
            !experimentSettings_.Get().asciiMode) {
            if (modeAllows && contextMatches && OpenPunctuationPalette(context)) *eaten = TRUE;
            return S_OK;
        }
        if (!modeAllows || !contextMatches) {
            RecordSelectionKeyHostResult(selectionKeyDiagnosticsEnabled_, "down-mode-context", wParam, shiftDown, controlDown,
                                         altDown, CanAcceptKeys(), experimentSettings_.Get().asciiMode,
                                         composition_ != nullptr, contextMatches, false, false, S_OK);
            return S_OK;
        }
        const bool canHandle = surface_.CanHandle(wParam, shiftDown, controlDown, altDown);
        if (!canHandle) {
            RecordSelectionKeyHostResult(selectionKeyDiagnosticsEnabled_, "down-cannot-handle", wParam, shiftDown, controlDown,
                                         altDown, CanAcceptKeys(), experimentSettings_.Get().asciiMode,
                                         composition_ != nullptr, contextMatches, false, false, S_OK);
            return S_OK;
        }
        const auto outcome = surface_.HandleVirtualKey(wParam, shiftDown, controlDown, altDown);
        if (!outcome.handled) {
            RecordSelectionKeyHostResult(selectionKeyDiagnosticsEnabled_, "down-outcome", wParam, shiftDown, controlDown, altDown,
                                         CanAcceptKeys(), experimentSettings_.Get().asciiMode,
                                         composition_ != nullptr, contextMatches, canHandle, false,
                                         S_OK, outcome.error);
            return S_OK;
        }
        auto renderedUpdate = outcome.update;
        if (experimentSettings_.Get().traditionalization) {
            yime::experiment::ApplyTraditionalization(&renderedUpdate);
        }
        RECT compositionRect{};
        bool compositionRectValid = false;
        yime::experiment::PhysicalEditResult physical;
        const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
            context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
            &plannedCompositionTermination_, renderedUpdate, &compositionRect, &compositionRectValid,
            false, nullptr, nullptr, nullptr, &physicalEpoch_, &physical);
        if (physical.consume(edit)) *eaten = TRUE;
        if (physical.superseded) return S_OK;
        if (FAILED(edit)) {
            RecordSelectionKeyHostResult(selectionKeyDiagnosticsEnabled_, "down-edit", wParam, shiftDown, controlDown, altDown,
                                         CanAcceptKeys(), experimentSettings_.Get().asciiMode,
                                         composition_ != nullptr, contextMatches, canHandle, true,
                                         edit, outcome.error);
            CancelPunctuationPalette(false);
            surface_.DisconnectForRecovery();
            return S_OK;
        }
        if (composition_) RememberCompositionContext(context);
        UpdateCandidateUI(context, renderedUpdate, compositionRectValid ? &compositionRect : nullptr);
        *eaten = TRUE;
        RecordSelectionKeyHostResult(selectionKeyDiagnosticsEnabled_, "down-success", wParam, shiftDown, controlDown, altDown,
                                     CanAcceptKeys(), experimentSettings_.Get().asciiMode,
                                     composition_ != nullptr, contextMatches, canHandle, true,
                                     edit, outcome.error);
    } catch (...) {
        CancelPunctuationPalette(false);
        surface_.DisconnectForRecovery();
    }
    return S_OK;
}

STDMETHODIMP YimeTextService::OnTestKeyUp([[maybe_unused]] ITfContext* context,
                                        [[maybe_unused]] WPARAM wParam, LPARAM, BOOL* eaten) {
    if (!eaten) return E_POINTER;
    *eaten = FALSE;
#ifndef YIME_TOUCH_PRODUCT
    *eaten = context && CanAcceptKeys() &&
             (wParam == VK_SHIFT || wParam == VK_LSHIFT || wParam == VK_RSHIFT) ? TRUE : FALSE;
#endif
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_ && touchFrontend_->OnHostKey(context, wParam, false)) *eaten = TRUE;
#endif
    return S_OK;
}

STDMETHODIMP YimeTextService::OnKeyUp(ITfContext* context, WPARAM wParam, LPARAM, BOOL* eaten) {
#ifdef YIME_TOUCH_PRODUCT
    if(!eaten)return E_POINTER;*eaten=FALSE;
#ifdef YIME_TOUCH_FRONTEND
    if (touchFrontend_ && touchFrontend_->OnHostKey(context, wParam, false)) *eaten = TRUE;
#endif
    return S_OK;
#endif
    if (!eaten) return E_POINTER;
    *eaten = FALSE;
    if (!context || !CanAcceptKeys() ||
        (wParam != VK_SHIFT && wParam != VK_LSHIFT && wParam != VK_RSHIFT)) return S_OK;
    const bool toggle = shiftTap_.OnKeyUp(wParam);
    *eaten = TRUE;
    if (toggle) {
        yime::experiment::ExperimentSettings updated;
        if (yime::experiment::ApplyExperimentSettingsCommand(
                yime::experiment::ExperimentSettingsCommand::ToggleAscii,
                yime::experiment::ResolveExperimentSettingsPath(), &updated) && languageBarItem_) {
            languageBarItem_->Refresh();
        }
    }
    return S_OK;
}

STDMETHODIMP YimeTextService::OnPreservedKey(ITfContext*, REFGUID, BOOL* eaten) {
    if (!eaten) return E_POINTER;
    *eaten = FALSE;
    return S_OK;
}

STDMETHODIMP YimeTextService::OnCompositionTerminated(TfEditCookie cookie, ITfComposition* composition) {
    HRESULT result = S_OK;
    if (composition_ == composition) {
        // Host-driven termination can arrive before the focus callback. Its
        // supplied write cookie is the last safe chance to cancel this range.
        // Our own confirmed commit/cancel already replaced it and must not be
        // erased, and EndComposition must never be called recursively here.
        if (!plannedCompositionTermination_) {
            ++physicalEpoch_;
            result = yime::experiment::ClearCompositionText(cookie, composition);
        }
        if (focusCancellationPending_ == composition) focusCancellationPending_ = nullptr;
        CancelPunctuationPalette(false);
        EndCandidateUI();
        composition_->Release();
        composition_ = nullptr;
        ForgetCompositionContext();
        if (!plannedCompositionTermination_) surface_.DisconnectForRecovery();
    }
    return result;
}

void YimeTextService::CancelUnconfirmedComposition() noexcept {
    if (!composition_ || !compositionContext_ || focusCancellationPending_ == composition_) return;
    ITfComposition* expected = composition_;
    // Keep the comparison identity alive even if a synchronous completion ends it.
    expected->AddRef();
    focusCancellationPending_ = expected;
    ShowCandidateUI(false);
    // Never synthesize Escape into whichever application now has focus.
    const HRESULT edit = yime::experiment::CancelCompositionInContext(
        compositionContext_, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
        &plannedCompositionTermination_, FocusCancellationCompleted, this);
    if (FAILED(edit) && focusCancellationPending_ == expected) {
        focusCancellationPending_ = nullptr;
        EndCandidateUI();
        surface_.DisconnectForRecovery();
    }
    expected->Release();
}

void YimeTextService::FocusCancellationCompleted(void* context, ITfComposition* expected,
    HRESULT result) noexcept {
    auto* service = static_cast<YimeTextService*>(context);
    if (service->focusCancellationPending_ == expected) service->focusCancellationPending_ = nullptr;
    if (result == S_FALSE) return; // Old composition was already ended/replaced.
    if (service->composition_ && service->composition_ != expected) return;
    service->EndCandidateUI();
    service->surface_.DisconnectForRecovery();
    if (SUCCEEDED(result) && !service->composition_) service->ForgetCompositionContext();
}

void YimeTextService::RememberCompositionContext(ITfContext* context) noexcept {
    if (!context || compositionContext_) return;
    compositionContext_ = context;
    compositionContext_->AddRef();
    context->GetDocumentMgr(&compositionDocument_);
    if (threadManager_ && compositionDocument_) {
        ITfDocumentMgr* focus = nullptr;
        compositionDocumentFocused_ = SUCCEEDED(threadManager_->GetFocus(&focus)) &&
                                      focus == compositionDocument_;
        if (focus) focus->Release();
    }
}

void YimeTextService::ForgetCompositionContext() noexcept {
    if (compositionDocument_) {
        compositionDocument_->Release();
        compositionDocument_ = nullptr;
    }
    if (compositionContext_) {
        compositionContext_->Release();
        compositionContext_ = nullptr;
    }
    compositionDocumentFocused_ = true;
}

void YimeTextService::UpdateCandidateUI(ITfContext* context, const yime::experiment::BrokerUpdate& update,
                                        const RECT* compositionRect) noexcept {
    if (update.rawInput.empty()) {
        EndCandidateUI();
        return;
    }
    ITfDocumentMgr* document = nullptr;
    if (FAILED(context->GetDocumentMgr(&document))) return;
    if (!candidateUI_) candidateUI_ = new (std::nothrow) CandidateListUIElement();
    if (!candidateUI_) {
        document->Release();
        return;
    }
    const auto& displaySettings = experimentSettings_.Get();
    if (update.candidates.empty() && !update.hasSentence) {
        candidateUI_->UpdateEmpty(document, L"无匹配候选，按退格修改");
    } else {
        candidateUI_->Update(document, update.candidates, update.selectedCandidateIndex,
                             displaySettings.candidateAnnotation,
                             update.hasSentence ? &update.sentence : nullptr);
    }
    document->Release();
    RECT anchor{};
    HWND owner = candidateOwnerAndFallbackAnchor(context, &anchor);
    if (compositionRect) anchor = *compositionRect;
    ITfUIElementMgr* manager = nullptr;
    const bool hasManager = threadManager_ &&
        SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfUIElementMgr), reinterpret_cast<void**>(&manager)));
    if (!candidateUIRegistered_) {
        BOOL showOwned = TRUE;
        if (hasManager) {
            candidateUIRegistered_ = SUCCEEDED(manager->BeginUIElement(candidateUI_, &showOwned, &candidateUIId_));
        }
        ownedCandidatePopupRequested_ = !candidateUIRegistered_ || showOwned != FALSE;
        candidateUI_->Show(CanAcceptKeys() ? TRUE : FALSE);
    } else if (hasManager) {
        manager->UpdateUIElement(candidateUIId_);
    }
    if (manager) manager->Release();
    const size_t popupSelection = update.candidates.empty() ? static_cast<size_t>(-1)
                                                             : update.selectedCandidateIndex;
    candidatePopup_.SetFontPoints(displaySettings.candidateFontPoints);
    candidatePopup_.SetFontFamily(widenUtf8(displaySettings.candidateFontFamily));
    candidatePopup_.SetAnnotationFontFollowsSettings(true);
    candidatePopup_.SetUseYinyuanFont(displaySettings.candidateAnnotation == "yinyuan");
    candidatePopup_.SetForgetEnabled(true);
    candidatePopup_.SetHorizontal(displaySettings.candidateLayout == "horizontal");
    const bool needsOwnedStatus = !candidateUI_->StatusDisplay().empty();
    if ((ownedCandidatePopupRequested_ || needsOwnedStatus) &&
        candidatePopup_.Update(candidateUI_->PopupCandidateRows(), anchor, owner,
                               compositionRect != nullptr, popupSelection,
                               update.hasSentence ? &update.sentence : nullptr,
                               update.activeSegmentStart, update.activeSegmentEnd,
							   needsOwnedStatus ? &candidateUI_->StatusDisplay() : nullptr)) {
        candidatePopup_.Show(CanAcceptKeys());
    } else {
        candidatePopup_.Show(false);
    }
}

void YimeTextService::UpdatePunctuationUI(ITfContext* context) noexcept {
    if (!context || !punctuationPalette_.IsActive() || context != punctuationContext_) return;
    ITfDocumentMgr* document = nullptr;
    if (FAILED(context->GetDocumentMgr(&document))) return;
    if (!candidateUI_) candidateUI_ = new (std::nothrow) CandidateListUIElement();
    if (!candidateUI_) {
        document->Release();
        return;
    }
    candidateUI_->UpdatePalette(document, punctuationPalette_.Candidates(),
                                punctuationPalette_.SelectedIndex(),
                                punctuationPalette_.StatusText(),
                                punctuationPalette_.Description());
    document->Release();

    RECT anchor{};
    HWND owner = candidateOwnerAndFallbackAnchor(context, &anchor);
    const bool textExtentAnchor =
        TryGetTextExtentAnchor(context, clientId_, composition_, &anchor);
    ITfUIElementMgr* manager = nullptr;
    const bool hasManager = threadManager_ &&
        SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfUIElementMgr),
                                                 reinterpret_cast<void**>(&manager)));
    if (!candidateUIRegistered_) {
        BOOL showOwned = TRUE;
        if (hasManager) {
            candidateUIRegistered_ = SUCCEEDED(
                manager->BeginUIElement(candidateUI_, &showOwned, &candidateUIId_));
        }
        // The TSF candidate-list interface has no status-row concept. Always
        // retain the owned popup so the local palette remains identifiable.
        ownedCandidatePopupRequested_ = true;
        candidateUI_->Show(CanAcceptKeys() ? TRUE : FALSE);
    } else if (hasManager) {
        manager->UpdateUIElement(candidateUIId_);
    }
    if (manager) manager->Release();

    const auto& displaySettings = experimentSettings_.Get();
    candidatePopup_.SetFontPoints(displaySettings.candidateFontPoints);
    candidatePopup_.SetFontFamily(widenUtf8(displaySettings.candidateFontFamily));
    candidatePopup_.SetAnnotationFontFollowsSettings(false);
    candidatePopup_.SetUseYinyuanFont(false);
    candidatePopup_.SetForgetEnabled(false);
    candidatePopup_.SetHorizontal(displaySettings.candidateLayout == "horizontal");
    const auto& status = candidateUI_->StatusDisplay();
    if (candidatePopup_.Update(candidateUI_->PopupCandidateRows(), anchor, owner, textExtentAnchor,
                               punctuationPalette_.SelectedIndex(), nullptr, -1, -1,
                               &status)) {
        candidatePopup_.Show(CanAcceptKeys());
    } else {
        candidatePopup_.Show(false);
    }
}

bool YimeTextService::OpenPunctuationPalette(ITfContext* context) noexcept {
    if (!context || !CanAcceptKeys() || experimentSettings_.Get().asciiMode ||
        !ContextMatchesComposition(context)) {
        return false;
    }
    std::string frozenCandidateId;
    if (composition_ && !surface_.CaptureCommitTarget(&frozenCandidateId)) return false;

    CancelPunctuationPalette(false);
    punctuationContext_ = context;
    punctuationContext_->AddRef();
    const auto& settings = experimentSettings_.Get();
    punctuationPalette_.Open(settings.asciiPunctuation, settings.fullShape,
                             std::move(frozenCandidateId));
    UpdatePunctuationUI(context);
    return true;
}

void YimeTextService::CancelPunctuationPalette(bool restoreCompositionUI) noexcept {
    if (!punctuationPalette_.IsActive() && !punctuationContext_) return;
    ITfContext* context = punctuationContext_;
    if (context) context->AddRef();
    punctuationPalette_.Cancel();
    if (punctuationContext_) {
        punctuationContext_->Release();
        punctuationContext_ = nullptr;
    }

    if (restoreCompositionUI && context && composition_ &&
        !surface_.CurrentUpdate().rawInput.empty()) {
        auto renderedUpdate = surface_.CurrentUpdate();
        if (experimentSettings_.Get().traditionalization) {
            yime::experiment::ApplyTraditionalization(&renderedUpdate);
        }
        UpdateCandidateUI(context, renderedUpdate, nullptr);
    } else {
        EndCandidateUI();
    }
    if (context) context->Release();
}

bool YimeTextService::CommitPunctuation(ITfContext* context,
                                        const std::string& punctuation,
                                        bool asynchronous) noexcept {
    if (!context || punctuation.empty() || !punctuationPalette_.IsActive() ||
        context != punctuationContext_) {
        return false;
    }

    yime::experiment::BrokerUpdate update;
    const std::string frozenCandidateId = punctuationPalette_.FrozenCandidateId();
    if (!frozenCandidateId.empty()) {
        const auto outcome = surface_.CommitCapturedCandidateWithSuffix(frozenCandidateId,
                                                                        punctuation);
        if (!outcome.handled) {
            CancelPunctuationPalette(false);
            surface_.DisconnectForRecovery();
            return false;
        }
        update = outcome.update;
    } else {
        update.commit = punctuation;
    }
    if (experimentSettings_.Get().traditionalization) {
        yime::experiment::ApplyTraditionalization(&update);
    }

    CancelPunctuationPalette(false);
    yime::experiment::PhysicalEditResult physical;
    const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
        context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
        &plannedCompositionTermination_, update, nullptr, nullptr, asynchronous,
        asynchronous ? AsyncBrokerEditCompletion : nullptr, this, nullptr, &physicalEpoch_, &physical);
    if (physical.superseded) return physical.consume(edit);
    if (FAILED(edit)) {
        if (!frozenCandidateId.empty()) surface_.DisconnectForRecovery();
        EndCandidateUI();
        return physical.consume(edit);
    }
    if (composition_) RememberCompositionContext(context);
    if (asynchronous) return true;
    UpdateCandidateUI(context, update, nullptr);
    return true;
}

void YimeTextService::CandidatePopupSelection(void* context, unsigned ordinal) noexcept {
    if (context) static_cast<YimeTextService*>(context)->SelectCandidateFromPopup(ordinal);
}

void YimeTextService::CandidatePopupForget(void* context, unsigned ordinal) noexcept {
    if (context) static_cast<YimeTextService*>(context)->ForgetCandidateFromPopup(ordinal);
}

void YimeTextService::CandidatePopupSentenceSelection(void* context) noexcept {
    if (context) static_cast<YimeTextService*>(context)->SelectSentenceFromPopup();
}

void YimeTextService::SelectCandidateFromPopup(unsigned ordinal) noexcept {
    if (punctuationPalette_.IsActive()) {
        if (ordinal < 1 || ordinal > 9 || !punctuationContext_ || !CanAcceptKeys()) return;
        ITfContext* context = punctuationContext_;
        context->AddRef();
        std::string punctuation;
        if (punctuationPalette_.ResolveOrdinal(ordinal, &punctuation)) {
            CommitPunctuation(context, punctuation, true);
        }
        context->Release();
        return;
    }
    if (ordinal < 1 || ordinal > 9 || !compositionContext_ || !CanAcceptKeys()) return;
    ITfContext* context = compositionContext_;
    context->AddRef();
    const auto outcome = surface_.HandleVirtualKey(static_cast<WPARAM>('0' + ordinal), true);
    if (!outcome.handled) {
        context->Release();
        return;
    }
    auto renderedUpdate = outcome.update;
    if (experimentSettings_.Get().traditionalization) {
        yime::experiment::ApplyTraditionalization(&renderedUpdate);
    }
    yime::experiment::PhysicalEditResult physical;
    const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
        context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
        &plannedCompositionTermination_, renderedUpdate, nullptr, nullptr, true,
        AsyncBrokerEditCompletion, this, nullptr, &physicalEpoch_, &physical);
    if (physical.superseded) { context->Release(); return; }
    if (FAILED(edit)) {
        surface_.DisconnectForRecovery();
        context->Release();
        return;
    }
    context->Release();
}

void YimeTextService::ForgetCandidateFromPopup(unsigned ordinal) noexcept {
    if (punctuationPalette_.IsActive()) return;
    if (ordinal < 1 || ordinal > 9 || !compositionContext_ || !CanAcceptKeys()) return;
    ITfContext* context = compositionContext_;
    context->AddRef();
    const auto outcome = surface_.ForgetCandidate(static_cast<size_t>(ordinal - 1));
    if (!outcome.handled) {
        context->Release();
        return;
    }
    auto renderedUpdate = outcome.update;
    if (experimentSettings_.Get().traditionalization) {
        yime::experiment::ApplyTraditionalization(&renderedUpdate);
    }
    UpdateCandidateUI(context, renderedUpdate, nullptr);
    context->Release();
}

void YimeTextService::SelectSentenceFromPopup() noexcept {
    if (!compositionContext_ || !CanAcceptKeys()) return;
    ITfContext* context = compositionContext_;
    context->AddRef();
    const auto outcome = surface_.CommitSentence();
    if (!outcome.handled) {
        context->Release();
        return;
    }
    auto renderedUpdate = outcome.update;
    if (experimentSettings_.Get().traditionalization) {
        yime::experiment::ApplyTraditionalization(&renderedUpdate);
    }
    yime::experiment::PhysicalEditResult physical;
    const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
        context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
        &plannedCompositionTermination_, renderedUpdate, nullptr, nullptr, true,
        AsyncBrokerEditCompletion, this, nullptr, &physicalEpoch_, &physical);
    if (physical.superseded) { context->Release(); return; }
    if (FAILED(edit)) {
        surface_.DisconnectForRecovery();
        context->Release();
        return;
    }
    context->Release();
}

void YimeTextService::CandidatePopupSegmentSelection(void* context, int start, int end) noexcept {
    if (context) static_cast<YimeTextService*>(context)->FocusSentenceSegmentFromPopup(start, end);
}

void YimeTextService::CandidatePopupSegmentExpansion(void* context, int start, int end) noexcept {
    if (context) static_cast<YimeTextService*>(context)->ExpandSentenceSegmentFromPopup(start, end);
}

void YimeTextService::AsyncBrokerEditCompletion(
    void* context, ITfContext* editContext,
    const yime::experiment::BrokerUpdate& update, HRESULT result) noexcept {
    if (context) {
        static_cast<YimeTextService*>(context)->CompleteAsyncBrokerEdit(
            editContext, update, result);
    }
}

void YimeTextService::CompleteAsyncBrokerEdit(
    ITfContext* editContext, const yime::experiment::BrokerUpdate& update,
    HRESULT result) noexcept {
    if (FAILED(result)) {
        surface_.DisconnectForRecovery();
        EndCandidateUI();
        return;
    }
    if (composition_) RememberCompositionContext(editContext);
    UpdateCandidateUI(editContext, update, nullptr);
}

void YimeTextService::LiveSettingsChanged(
    void* context, const yime::experiment::ExperimentSettings& settings) noexcept {
    if (context) static_cast<YimeTextService*>(context)->RefreshLiveSettings(settings);
}

void YimeTextService::RefreshLiveSettings(
    const yime::experiment::ExperimentSettings& settings) noexcept {
    if (!CanAcceptKeys()) {
        ShowCandidateUI(false);
        return;
    }
    if (punctuationPalette_.IsActive()) {
        UpdatePunctuationUI(punctuationContext_);
        return;
    }
    if (!compositionContext_ || surface_.CurrentUpdate().rawInput.empty()) return;
    ITfContext* context = compositionContext_;
    context->AddRef();
    auto renderedUpdate = surface_.CurrentUpdate();
    if (settings.traditionalization) {
        yime::experiment::ApplyTraditionalization(&renderedUpdate);
    }
    UpdateCandidateUI(context, renderedUpdate, nullptr);
    context->Release();
}

void YimeTextService::FocusSentenceSegmentFromPopup(int start, int end) noexcept {
    if (!compositionContext_ || !CanAcceptKeys() || start < 0 || end <= start) return;
    ITfContext* context = compositionContext_;
    context->AddRef();
    const auto outcome = surface_.FocusSentenceSegment(start, end);
    if (!outcome.handled) {
        context->Release();
        return;
    }
    auto renderedUpdate = outcome.update;
    if (experimentSettings_.Get().traditionalization) {
        yime::experiment::ApplyTraditionalization(&renderedUpdate);
    }
    yime::experiment::PhysicalEditResult physical;
    const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
        context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
        &plannedCompositionTermination_, renderedUpdate, nullptr, nullptr, true,
        AsyncBrokerEditCompletion, this, nullptr, &physicalEpoch_, &physical);
    if (physical.superseded) { context->Release(); return; }
    if (FAILED(edit)) {
        surface_.DisconnectForRecovery();
        context->Release();
        return;
    }
    context->Release();
}

void YimeTextService::ExpandSentenceSegmentFromPopup(int start, int end) noexcept {
    if (!compositionContext_ || !CanAcceptKeys() || start < 0 || end <= start) return;
    ITfContext* context = compositionContext_;
    context->AddRef();
    const auto outcome = surface_.ExpandSentenceSegment(start, end);
    if (!outcome.handled) {
        context->Release();
        return;
    }
    auto renderedUpdate = outcome.update;
    if (experimentSettings_.Get().traditionalization) {
        yime::experiment::ApplyTraditionalization(&renderedUpdate);
    }
    yime::experiment::PhysicalEditResult physical;
    const HRESULT edit = yime::experiment::ApplyBrokerUpdateToContext(
        context, clientId_, static_cast<ITfCompositionSink*>(this), &composition_,
        &plannedCompositionTermination_, renderedUpdate, nullptr, nullptr, true,
        AsyncBrokerEditCompletion, this, nullptr, &physicalEpoch_, &physical);
    if (physical.superseded) { context->Release(); return; }
    if (FAILED(edit)) {
        surface_.DisconnectForRecovery();
        context->Release();
        return;
    }
    context->Release();
}

void YimeTextService::EndCandidateUI() noexcept {
    if (candidateUIRegistered_ && threadManager_) {
        ITfUIElementMgr* manager = nullptr;
        if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfUIElementMgr), reinterpret_cast<void**>(&manager)))) {
            manager->EndUIElement(candidateUIId_);
            manager->Release();
        }
    }
    candidateUIRegistered_ = false;
    candidateUIId_ = 0;
    ownedCandidatePopupRequested_ = false;
    candidatePopup_.Destroy();
    if (candidateUI_) {
        candidateUI_->Show(FALSE);
        candidateUI_->Release();
        candidateUI_ = nullptr;
    }
}

void YimeTextService::ShowCandidateUI(bool show) noexcept {
    if (!candidateUI_) return;
    show = show && (!composition_ || focusCancellationPending_ != composition_);
    candidateUI_->Show(show ? TRUE : FALSE);
    candidatePopup_.Show(show && ownedCandidatePopupRequested_);
    if (!candidateUIRegistered_ || !threadManager_) return;
    ITfUIElementMgr* manager = nullptr;
    if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfUIElementMgr), reinterpret_cast<void**>(&manager)))) {
        manager->UpdateUIElement(candidateUIId_);
        manager->Release();
    }
}

void YimeTextService::AddLanguageBar() noexcept {
    if (languageBarItem_ || !threadManager_) return;
    const bool directTest = GetEnvironmentVariableW(
        L"YIME_TEXTSERVICE_EXPERIMENT_DIRECT_TEST", nullptr, 0) > 0;
    if (directTest) {
        // A directly loaded test DLL must not discover/launch an installed
        // Runtime or tool through the language bar's registration fallback.
        // Its caller supplies the private Broker and settings fixture already.
        // Keep real click/state callbacks, but inject no external side effects.
        languageBarItem_ = new (std::nothrow) LanguageBarItem(
            yime::experiment::ResolveExperimentSettingsPath(),
            [](HMENU, POINT, void*) noexcept -> UINT { return 0; }, nullptr,
            [](UINT, const std::wstring&, void*) noexcept { return false; }, nullptr,
            [](const std::wstring&, void*) noexcept { return false; }, nullptr);
    } else {
        languageBarItem_ = new (std::nothrow) LanguageBarItem();
    }
    if (!languageBarItem_) return;
    languageBarItem_->SetSettingsChangedHandler(LiveSettingsChanged, this);
    ITfLangBarItemMgr* manager = nullptr;
    const HRESULT managerResult = threadManager_->QueryInterface(
        __uuidof(ITfLangBarItemMgr), reinterpret_cast<void**>(&manager));
    HRESULT addResult = E_NOINTERFACE;
    HRESULT statusResult = E_NOINTERFACE;
    DWORD managerStatus = 0;
    if (SUCCEEDED(managerResult)) {
        addResult = manager->AddItem(languageBarItem_);
        languageBarItemAdded_ = addResult == S_OK;
        if (languageBarItemAdded_) {
            statusResult = manager->GetItemsStatus(1, &GUID_YimeTextServiceExperimentLangBar,
                                                   &managerStatus);
        }
        manager->Release();
    }
    RecordLanguageBarHostResult(managerResult, addResult, statusResult, managerStatus);
}

void YimeTextService::RemoveLanguageBar() noexcept {
    if (!languageBarItem_) return;
    languageBarItem_->SetSettingsChangedHandler(nullptr, nullptr);
    if (languageBarItemAdded_ && threadManager_) {
        ITfLangBarItemMgr* manager = nullptr;
        if (SUCCEEDED(threadManager_->QueryInterface(__uuidof(ITfLangBarItemMgr), reinterpret_cast<void**>(&manager)))) {
            manager->RemoveItem(languageBarItem_);
            manager->Release();
        }
    }
    languageBarItemAdded_ = false;
    languageBarItem_->Release();
    languageBarItem_ = nullptr;
}

#ifdef YIME_TOUCH_PRODUCT
#include "InputAbortDiagnostic.h"
STDMETHODIMP YimeTextService::ConnectDedicated(LPCWSTR pipe,DWORD pid,LPCWSTR image,BSTR* response){
    const auto diagnostic=[&](yime::abortdiag::Reason reason,HRESULT hr) noexcept {
        yime::abortdiag::State state;state.manager=threadManager_!=nullptr;state.keyFocus=keyEventFocused_;
        yime::abortdiag::Emit(yime::abortdiag::Stage::ServiceConnect,reason,static_cast<uint32_t>(hr),state);
    };
    if(!response){yime::abortdiag::Emit(yime::abortdiag::Stage::ServiceConnect,yime::abortdiag::Reason::MissingOutput,static_cast<uint32_t>(E_POINTER));return E_POINTER;}*response=nullptr;
    if(!threadManager_ || !keyEventFocused_){diagnostic(!threadManager_?yime::abortdiag::Reason::NoManager:yime::abortdiag::Reason::KeyFocusMissing,E_ABORT);return E_ABORT;}
    if(GetCurrentThreadId()!=dedicatedThread_){yime::abortdiag::Emit(yime::abortdiag::Stage::ServiceConnect,yime::abortdiag::Reason::WrongThread,static_cast<uint32_t>(RPC_E_WRONG_THREAD));return RPC_E_WRONG_THREAD;}
    if(!dedicated_)dedicated_=new(std::nothrow) DedicatedTouchRoute(threadManager_,clientId_);
    if(!dedicated_)return E_OUTOFMEMORY;
    auto* route=dedicated_;route->AddRef();const HRESULT result=route->Connect(pipe,pid,image,response);route->Release();return result;
}
STDMETHODIMP YimeTextService::ActionDedicated(LPCSTR action,BSTR* response){
    const auto diagnostic=[&](yime::abortdiag::Reason reason,HRESULT hr) noexcept {
        yime::abortdiag::State state;state.route=dedicated_!=nullptr;state.manager=threadManager_!=nullptr;state.keyFocus=keyEventFocused_;
        yime::abortdiag::Emit(yime::abortdiag::Stage::ServiceAction,reason,static_cast<uint32_t>(hr),state);
    };
    if(!response){yime::abortdiag::Emit(yime::abortdiag::Stage::ServiceAction,yime::abortdiag::Reason::MissingOutput,static_cast<uint32_t>(E_POINTER));return E_POINTER;}*response=nullptr;
    if(!dedicated_ || !threadManager_ || !keyEventFocused_){diagnostic(!dedicated_?yime::abortdiag::Reason::NoRoute:!threadManager_?yime::abortdiag::Reason::NoManager:yime::abortdiag::Reason::KeyFocusMissing,E_ABORT);return E_ABORT;}
    if(GetCurrentThreadId()!=dedicatedThread_){yime::abortdiag::Emit(yime::abortdiag::Stage::ServiceAction,yime::abortdiag::Reason::WrongThread,static_cast<uint32_t>(RPC_E_WRONG_THREAD));return RPC_E_WRONG_THREAD;}
    auto* route=dedicated_;route->AddRef();const HRESULT result=route->Action(action,response);route->Release();return result;
}
STDMETHODIMP YimeTextService::PollDedicated(BSTR* response){
    const auto diagnostic=[&](yime::abortdiag::Reason reason,HRESULT hr) noexcept {
        yime::abortdiag::State state;state.route=dedicated_!=nullptr;state.manager=threadManager_!=nullptr;
        yime::abortdiag::Emit(yime::abortdiag::Stage::ServicePoll,reason,static_cast<uint32_t>(hr),state);
    };
    if(!response){yime::abortdiag::Emit(yime::abortdiag::Stage::ServicePoll,yime::abortdiag::Reason::MissingOutput,static_cast<uint32_t>(E_POINTER));return E_POINTER;}*response=nullptr;
    if(!dedicated_ || !threadManager_){diagnostic(!dedicated_?yime::abortdiag::Reason::NoRoute:yime::abortdiag::Reason::NoManager,E_ABORT);return E_ABORT;}
    if(GetCurrentThreadId()!=dedicatedThread_){yime::abortdiag::Emit(yime::abortdiag::Stage::ServicePoll,yime::abortdiag::Reason::WrongThread,static_cast<uint32_t>(RPC_E_WRONG_THREAD));return RPC_E_WRONG_THREAD;}
    // A lost key focus must still let the caller consume the revoked result.
    auto* route=dedicated_;route->AddRef();const HRESULT result=route->Poll(this,response);route->Release();return result;
}
STDMETHODIMP YimeTextService::DisconnectDedicated(){
    if(threadManager_ && GetCurrentThreadId()!=dedicatedThread_)return RPC_E_WRONG_THREAD;
    if(dedicated_)dedicated_->Disconnect();return S_OK;
}
#endif
