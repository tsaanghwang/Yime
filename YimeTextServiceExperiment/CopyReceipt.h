#pragma once
// Private to TouchFrontendEndpoint. Only the trace-only Ctrl+C receipt uses this.
namespace {
constexpr UINT CopyWake = WM_APP + 245;
struct CopyTrace {
    DWORD before = 0, after = 0;
    unsigned downs = 0, ups = 0;
    bool tested = false, checked = false, inserted = false;
    LONGLONG since = 0;
    bool eligible(DWORD current, bool ours) const noexcept {
        return inserted && checked && !tested && downs == 1 && ups == 1 &&
            before && current && before != current && ours && (!after || after == current);
    }
    bool timely(LONGLONG now, LONGLONG frequency) const noexcept {
        return since > 0 && now >= since && now - since <= 5 * frequency / 1000;
    }
};

struct CopyState {
    HWND source{}, focus{}, wake{};
    DWORD thread{};
    HANDLE stop{}, ready{}, pending{};
    HMODULE module{};
    enum Status { Open, Suspect, Revoked, Accepted };
    std::atomic<Status> status{Open};
    std::atomic<bool> listening{false};
    enum Read { Pending, Nonempty, Invalid };
    std::atomic<Read> read{Pending};
    ~CopyState() {
        if (stop) CloseHandle(stop);
        if (ready) CloseHandle(ready);
        if (pending) CloseHandle(pending);
    }
    void notify() const noexcept {
        if (wake && WaitForSingleObject(stop,0)==WAIT_TIMEOUT) PostMessageW(wake,CopyWake,0,0);
    }
    void revoke() noexcept {
        Status s = status.load();
        while (s != Revoked && s != Accepted) {
            if (status.compare_exchange_weak(s,Revoked)) { notify(); return; }
        }
    }
    bool sameFocus() const noexcept {
        GUITHREADINFO a{sizeof(a)}, b{sizeof(b)};
        return source && focus && GetForegroundWindow()==source &&
            GetGUIThreadInfo(thread,&a) && a.hwndActive==source && a.hwndFocus==focus &&
            GetAncestor(focus,GA_ROOT)==source && GetGUIThreadInfo(0,&b) &&
            b.hwndActive==source && b.hwndFocus==focus && GetForegroundWindow()==source;
    }
    void observe(bool original, bool consistent) noexcept {
        if (!consistent || (original && status.load()==Suspect)) { revoke(); return; }
        Status expected=Open;
        if (!original) status.compare_exchange_strong(expected,Suspect);
    }
    static CopyState*& current() noexcept { static thread_local CopyState* ptr=nullptr; return ptr; }
    static void CALLBACK event(HWINEVENTHOOK,DWORD,HWND h,LONG,LONG,DWORD,DWORD) noexcept {
        auto* s=current();
        if (s) s->observe(h==s->source,h && s->sameFocus());
    }
    static DWORD WINAPI run(void* param) noexcept {
        HMODULE pin{};
        {
            std::unique_ptr<std::shared_ptr<CopyState>> keep(static_cast<std::shared_ptr<CopyState>*>(param));
            auto* s=keep->get();
            pin=s->module;
            current()=s;
            auto hook=SetWinEventHook(EVENT_SYSTEM_FOREGROUND,EVENT_SYSTEM_FOREGROUND,nullptr,
                                      event,0,0,WINEVENT_OUTOFCONTEXT);
            s->listening=hook!=nullptr;
            SetEvent(s->ready);
            if (hook) {
                HANDLE signals[]{s->stop,s->pending};
                LONGLONG until=0;
                const auto frequency=hostKeyFrequency();
                for (;;) {
                    DWORD timeout=INFINITE;
                    if (until) {
                        const auto remaining=until-hostKeyNow();
                        if (remaining<0) { s->revoke(); break; }
                        timeout=static_cast<DWORD>(remaining*1000/frequency+1);
                    }
                    auto result=MsgWaitForMultipleObjects(2,signals,FALSE,timeout,QS_ALLINPUT);
                    if (result==WAIT_OBJECT_0+1) { until=hostKeyNow()+5*frequency/1000; continue; }
                    if (result==WAIT_TIMEOUT) continue;
                    if (result!=WAIT_OBJECT_0+2) break;
                    MSG msg{};
                    while (PeekMessageW(&msg,nullptr,0,0,PM_REMOVE)) DispatchMessageW(&msg);
                }
                s->revoke();
                UnhookWinEvent(hook);
            }
            current()=nullptr;
        }
        FreeLibraryAndExitThread(pin,0);
    }
};

class CopyProbe final : public ITfTextEditSink, public ITfEditSession {
    LONG refs=1;
    std::shared_ptr<CopyState> state;
    ComPtr<ITfContext> context;
public:
    CopyProbe(std::shared_ptr<CopyState> s,ITfContext* c):state(s),context(c){}
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID id,void** out) override {
        if (!out) return E_POINTER;
        *out=nullptr;
        if (id==IID_IUnknown || id==IID_ITfTextEditSink) *out=static_cast<ITfTextEditSink*>(this);
        else if (id==IID_ITfEditSession) *out=static_cast<ITfEditSession*>(this);
        else return E_NOINTERFACE;
        AddRef(); return S_OK;
    }
    ULONG STDMETHODCALLTYPE AddRef() override { return InterlockedIncrement(&refs); }
    ULONG STDMETHODCALLTYPE Release() override {
        auto n=InterlockedDecrement(&refs);
        if (!n) delete this;
        return n;
    }
    HRESULT STDMETHODCALLTYPE OnEndEdit(ITfContext* c,TfEditCookie,ITfEditRecord* record) override {
        BOOL changed=TRUE;
        if (c!=context.Get() || !record || record->GetSelectionStatus(&changed)!=S_OK || changed)
            state->revoke();
        return S_OK;
    }
    HRESULT STDMETHODCALLTYPE DoEditSession(TfEditCookie cookie) override {
        if (state->status==CopyState::Revoked) return S_OK;
        TF_SELECTION s{}; ULONG got=0; BOOL empty=TRUE;
        const bool ok=context->GetSelection(cookie,TF_DEFAULT_SELECTION,1,&s,&got)==S_OK &&
            got==1 && s.range && s.range->IsEmpty(cookie,&empty)==S_OK && !empty;
        if (s.range) s.range->Release();
        state->read=ok ? CopyState::Nonempty : CopyState::Invalid;
        state->notify();
        return S_OK;
    }
};

struct CopyWatch {
    std::shared_ptr<CopyState> state=std::make_shared<CopyState>();
    ComPtr<CopyProbe> probe;
    ComPtr<ITfSource> source;
    DWORD cookie=TF_INVALID_COOKIE;
    ~CopyWatch() {
        if (state->stop) SetEvent(state->stop);
        state->revoke();
        if (source && cookie!=TF_INVALID_COOKIE) source->UnadviseSink(cookie);
    }
    bool start(const Lease& target,HWND wake) {
        auto& s=*state;
        s.source=target.window; s.focus=target.focus; s.thread=target.thread; s.wake=wake;
        s.stop=CreateEventW(nullptr,TRUE,FALSE,nullptr);
        s.ready=CreateEventW(nullptr,TRUE,FALSE,nullptr);
        s.pending=CreateEventW(nullptr,FALSE,FALSE,nullptr);
        if (!s.stop || !s.ready || !s.pending || !s.sameFocus()) return false;
        probe.Attach(new CopyProbe(state,target.context.Get()));
        if (FAILED(target.context.As(&source)) ||
            source->AdviseSink(IID_ITfTextEditSink,static_cast<ITfTextEditSink*>(probe.Get()),&cookie)!=S_OK ||
            cookie==TF_INVALID_COOKIE) return false;
        auto* keep=new std::shared_ptr<CopyState>(state);
        if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS,
                                reinterpret_cast<LPCWSTR>(&CopyState::run),&s.module)) { delete keep; return false; }
        HANDLE worker=CreateThread(nullptr,0,CopyState::run,keep,0,nullptr);
        if (!worker) { delete keep; FreeLibrary(s.module); return false; }
        CloseHandle(worker);
        return WaitForSingleObject(s.ready,20)==WAIT_OBJECT_0 && s.listening && s.sameFocus();
    }
};
}
