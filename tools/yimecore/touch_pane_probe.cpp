// Disposable native input-pane experiment. No registration, keystrokes,
// hooks, installation, profile activation, clipboard or document reads.
#define NOMINMAX
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <shobjidl.h>
#include <msctf.h>
#include <inputpaneinterop.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.UI.ViewManagement.h>
#include <wrl.h>
#include <atomic>
#include <cstdio>
#include <share.h>
#include <string>
#include "../../YimeTextServiceExperiment/TouchDeploymentIdentity.h"

using namespace winrt::Windows::UI::ViewManagement;
using Microsoft::WRL::ComPtr;
static FILE* logFile;
static HWND host, edit;
static bool observer;
static std::atomic<int> showing{}, hiding{};

static bool focused() {
    GUITHREADINFO info{sizeof(info)};
    return GetForegroundWindow()==host && GetGUIThreadInfo(0,&info) && info.hwndFocus==edit;
}
static void record(const char* event, HRESULT hr=S_OK, int detail=-1) {
    std::fprintf(logFile,"%llu %s hr=%08lx value=%d edit_focused=%d\n",
                 GetTickCount64(),event,hr,detail,int(focused()));
    std::fflush(logFile);
}

class Handler final : public Microsoft::WRL::RuntimeClass<
        Microsoft::WRL::RuntimeClassFlags<Microsoft::WRL::ClassicCom>,IFrameworkInputPaneHandler> {
public:
    bool cross=false;
    HRESULT STDMETHODCALLTYPE Showing(RECT* r,BOOL) override {
        ++showing; record(cross?"cross.show":"framework.show",S_OK,r && !IsRectEmpty(r)); return S_OK;
    }
    HRESULT STDMETHODCALLTYPE Hiding(BOOL) override {
        ++hiding; record(cross?"cross.hide":"framework.hide"); return S_OK;
    }
};

static LRESULT CALLBACK windowProc(HWND h,UINT m,WPARAM w,LPARAM l) {
    if (m==WM_SETFOCUS && h==host && edit) SetFocus(edit);
    if (m==WM_CLOSE) {PostQuitMessage(0);return 0;}
    return DefWindowProcW(h,m,w,l);
}

static bool pump(DWORD ms) {
    const auto until=GetTickCount64()+ms;
    for (;;) {
        MSG m{};
        while (PeekMessageW(&m,nullptr,0,0,PM_REMOVE)) {
            if (m.message==WM_QUIT) return false;
            TranslateMessage(&m); DispatchMessageW(&m);
        }
        auto now=GetTickCount64();
        if (now>=until) return true;
        MsgWaitForMultipleObjects(0,nullptr,FALSE,static_cast<DWORD>(until-now),QS_ALLINPUT);
    }
}

struct Pane {
    ComPtr<IFrameworkInputPane> framework;
    DWORD cookie{};
    bool advised=false;
    InputPane pane{nullptr};
    IInputPaneControl control{nullptr};
    InputPane::Showing_revoker onShow;
    InputPane::Hiding_revoker onHide;
    void listen(HWND window,bool cross=false) {
        auto hr=CoCreateInstance(CLSID_FrameworkInputPane,nullptr,CLSCTX_INPROC_SERVER,IID_PPV_ARGS(&framework));
        record(cross?"cross.create":"framework.create",hr);
        if (framework) {
            auto handler=Microsoft::WRL::Make<Handler>();
            handler->cross=cross;
            hr=framework->AdviseWithHWND(window,handler.Get(),&cookie);
            advised=SUCCEEDED(hr);
            record(cross?"cross.advise":"framework.advise",hr);
        }
        try {
            auto interop=winrt::get_activation_factory<InputPane,IInputPaneInterop>();
            winrt::check_hresult(interop->GetForWindow(window,winrt::guid_of<InputPane>(),winrt::put_abi(pane)));
            if(cross){
                record("cross.winrt.get");
                onShow=pane.Showing(winrt::auto_revoke,[](auto const&,auto const&){++showing;record("cross.winrt.show");});
                onHide=pane.Hiding(winrt::auto_revoke,[](auto const&,auto const&){++hiding;record("cross.winrt.hide");});
                record("cross.winrt.listen");
                return;
            }
            record("winrt.get");
            control=pane.try_as<IInputPaneControl>();
            record("winrt.control",S_OK,control?1:0);
            onShow=pane.Showing(winrt::auto_revoke,[](auto const&,auto const&){++showing;record("winrt.show");});
            onHide=pane.Hiding(winrt::auto_revoke,[](auto const&,auto const&){++hiding;record("winrt.hide");});
            record("winrt.listen");
        }catch(winrt::hresult_error const& e){record(cross?"cross.winrt.error":"winrt.error",e.code());}
    }
    int lastRect=-2, lastVisible=-2;
    void observe() {
        if(!pane)return;
        try {
            const auto r=pane.OccludedRect();
            // A floating pane can report positive width with zero height.
            int rect=r.Width<=0 ? 0 : r.Height>0 ? 1 : 2;
            if(rect!=lastRect){lastRect=rect;record("winrt.rect",S_OK,rect);}
            if(control){
                int visible=control.Visible();
                if(visible!=lastVisible){lastVisible=visible;record("winrt.visible",S_OK,visible);}
            }
        } catch(winrt::hresult_error const& e){if(lastVisible!=-3)record("winrt.observe.error",e.code());lastVisible=-3;control=nullptr;}
    }
    int visible() {
        RECT r{};
        if (framework && SUCCEEDED(framework->Location(&r))) return !IsRectEmpty(&r);
        return -1;
    }
    void request(bool show) {
        if (!pane || !focused()) {record("request.skipped");return;}
        try {
            bool ok=show?pane.TryShow():pane.TryHide();
            record(show?"TryShow":"TryHide",S_OK,ok);
        }catch(winrt::hresult_error const& e){record(show?"TryShow":"TryHide",e.code());}
    }
    ~Pane(){if(advised)framework->Unadvise(cookie);}
};

static void observeProfile(ITfInputProcessorProfileMgr* mgr) {
    static GUID last{};
    TF_INPUTPROCESSORPROFILE p{};
    if (mgr && focused() && mgr->GetActiveProfile(GUID_TFCAT_TIP_KEYBOARD,&p)==S_OK && last!=p.guidProfile) {
        last=p.guidProfile;
        wchar_t id[40]{};
        StringFromGUID2(last,id,40);
        std::fprintf(logFile,"%llu profile=%ls\n",GetTickCount64(),id);
        std::fflush(logFile);
    }
}

// Foreground-only experiment. This is compiled into the test host, never
// into an installed TIP. No command sent to the preview can perform an edit.
static constexpr wchar_t signalKey[]=L"Yime.InputPaneProbe.Visibility.v1";
static constexpr wchar_t previewKey[]=L"Yime.InputPaneProbe.Preview.v1";
static DWORD previewPid;
static HWND previewWindow;
static BOOL CALLBACK findPreview(HWND h,LPARAM) {
    DWORD pid=0;
    GetWindowThreadProcessId(h,&pid);
    if(pid==previewPid && GetPropW(h,previewKey)==host){previewWindow=h;return FALSE;}
    return TRUE;
}
static bool isYimeSelected(ITfInputProcessorProfileMgr* mgr) {
    GUID tip{},profile{};
    TF_INPUTPROCESSORPROFILE p{};
    return mgr && focused() &&
        CLSIDFromString(YIME_WIDE_LITERAL(YIME_TOUCH_CLSID_TEXT),&tip)==S_OK &&
        CLSIDFromString(YIME_WIDE_LITERAL(YIME_TOUCH_PROFILE_TEXT),&profile)==S_OK &&
        mgr->GetActiveProfile(GUID_TFCAT_TIP_KEYBOARD,&p)==S_OK &&
        p.dwProfileType==TF_PROFILETYPE_INPUTPROCESSOR && p.clsid==tip && p.guidProfile==profile;
}
static int coordinate(HWND instructions,bool checkOnly) {
    if(!SetPropW(host,signalKey,reinterpret_cast<HANDLE>(2)))return 10;
    wchar_t path[MAX_PATH]{};
    GetModuleFileNameW(nullptr,path,MAX_PATH);
    std::wstring dir(path);
    dir.resize(dir.find_last_of(L"\\/")+1);
    const auto exe=dir+L"YimeTouchKeyboard.exe";
    std::wstring cmd=L"\""+exe+L"\" --preview --native-cn-phase1 --tray-preview --pane-test-owner "+
        std::to_wstring(UINT_PTR(host));
    STARTUPINFOW si{};si.cb=sizeof(si);
    PROCESS_INFORMATION pi{};
    if(!CreateProcessW(exe.c_str(),cmd.data(),nullptr,nullptr,FALSE,0,nullptr,dir.c_str(),&si,&pi)){
        record("preview.launch.failed",HRESULT_FROM_WIN32(GetLastError()));return 11;
    }
    previewPid=pi.dwProcessId;
    CloseHandle(pi.hThread);
    Pane local;
    local.listen(host);
    ComPtr<ITfInputProcessorProfileMgr> profiles;
    record("profile.query",CoCreateInstance(CLSID_TF_InputProcessorProfiles,nullptr,CLSCTX_INPROC_SERVER,IID_PPV_ARGS(&profiles)));
    const auto start=GetTickCount64();
    ULONGLONG ready=0,request=0,edge=0;
    int last=-1,shown=-1,lastProfile=-1,observed=0,sequence=2;
    bool waiting=false,openAfterHide=false,issued=false;
    int result=0;
    auto signal=[&](bool show) {
        ++sequence;
        if((sequence & 1)!=int(show))++sequence;
        const BOOL ok=SetPropW(host,signalKey,reinterpret_cast<HANDLE>(INT_PTR(sequence)));
        record(show?"signal.show":"signal.hide",ok?S_OK:HRESULT_FROM_WIN32(GetLastError()),sequence);
        issued=show;
    };
    while(pump(40)){
        const auto now=GetTickCount64();
        if(WaitForSingleObject(pi.hProcess,0)!=WAIT_TIMEOUT){record("preview.ended");result=12;break;}
        if(!previewWindow){
            EnumWindows(findPreview,0);
            if(now-start>90000){record("preview.timeout");result=13;break;}
            if(!previewWindow)continue;
            ready=now;
            record("preview.ready");
        }
        int current=IsWindowVisible(previewWindow)!=FALSE;
        if(shown!=current){
            shown=current;record("preview.visible",S_OK,shown);
        }
        if(checkOnly){
            if(now-ready>300 && sequence==2)signal(true);
            if(now-ready>1100 && sequence==3){
                if(!shown||!focused()){result=14;break;}
                signal(false);
            }
            if(now-ready>1800){result=shown?15:0;record("ipc.check",S_OK,result);break;}
            continue;
        }
        if(now-ready>180000){record("test.timeout");break;}
        observeProfile(profiles.Get());
        bool selected=isYimeSelected(profiles.Get());
        int visible=local.visible();
        if(visible!=last){record("location",S_OK,visible);last=visible;}
        if(lastProfile!=int(selected)){
            lastProfile=selected;
            record("yime.selected",S_OK,lastProfile);
            SetWindowTextW(host,selected?L"音元已就绪 · 点一次系统触摸键盘按钮":L"等待音元拼音（56键触摸盘） · 仅本窗口");
            SetWindowTextW(instructions,selected?
                L"点系统键盘按钮后等 5 秒。若音元盘出现，再点同一按钮。完成后关闭测试窗。":
                L"请在空白框内选择「音元拼音（56键触摸盘）」。无需打字。如没有该选项请关闭窗口。");
        }
        if(!selected){
            if(issued)signal(false);
            waiting=false;request=0;edge=0;observed=showing.load();continue;
        }
        // Dedupe the two APIs and redundant notifications. A stale show
        // without a nonempty region is not a request to switch surfaces.
        const int events=showing.load();
        if(events!=observed){observed=events;if(!waiting)edge=now;}
        if(edge && now-edge>1000)edge=0;
        if(!waiting && edge && visible==1){
            edge=0;
            openAfterHide=!shown;
            if(shown)signal(false);
            waiting=true;request=now;
            local.request(false);
            continue;
        }
        if(waiting && now-request>3000){
            waiting=false;edge=0;
            record("pane.did-not-close");SetWindowTextW(host,L"系统键盘未及时收起 · 请关闭测试窗");
        }
        if(waiting && visible==0 && now-request<=3000){
            waiting=false;
            record("pane.closed",S_OK,int(now-request));
            if(openAfterHide && isYimeSelected(profiles.Get()))signal(true);
        }
    }
    record("test.end",S_OK,result);
    RemovePropW(host,signalKey);
    if(WaitForSingleObject(pi.hProcess,6000)!=WAIT_OBJECT_0){record("preview.cleanup.pending");result=16;}
    CloseHandle(pi.hProcess);
    return result;
}

static void run(HWND window,int mode,HWND instructions) {
    Pane local,cross;
    local.listen(window);
    if(observer)cross.listen(host,true);
    ComPtr<ITfInputProcessorProfileMgr> profiles;
    if (!observer) record("profile.query",CoCreateInstance(CLSID_TF_InputProcessorProfiles,nullptr,
        CLSCTX_INPROC_SERVER,IID_PPV_ARGS(&profiles)));
    int last=-2;
    bool triedShow=false,triedHide=false;
    ULONGLONG start=GetTickCount64(),seen=0;
    const ULONGLONG timeout=mode?180000:10500;
    ULONGLONG requested=0,hidden=0,ready=0;
    bool armed=false;
    HWND card=nullptr;
    const wchar_t* result=nullptr;
    local.observe();
    record("start",S_OK,local.visible());
    const bool alreadyVisible=local.visible()==1 || local.lastVisible==1 || local.lastRect>0;
    while (IsWindow(host) && pump(80)) {
        const auto now=GetTickCount64();
        local.observe();
        const int visible=local.visible();
        if (last!=visible) {last=visible;record("location",S_OK,visible);}
        if (!observer) observeProfile(profiles.Get());
        if (now-start>timeout) {
            record("probe.timeout");
            result=L"已到测试时限。可关闭此窗口。";
            break;
        }
        if(mode==1)continue;
        if(mode==2 || mode==3){
            // Only on a fresh, visible edge while the disposable edit has
            // focus. Never try to dismiss an already open or unrelated pane.
            if(!focused()){
                if(seen){
                    record("handoff.focus-lost");
                    result=L"观察期间测试框失去焦点，已停止本轮。";
                    break;
                }
                armed=false;ready=0;continue;
            }
            if(visible==0 && !seen){
                if(!ready)ready=now;
                if(!armed && now-ready>=350){
                    armed=true;
                    record("handoff.ready");
                    if(!observer)SetWindowTextW(host,mode==3
                        ?L"已就绪 · 只点一次触摸键盘，请勿切换输入法，等 7 秒"
                        :L"已就绪 · 请点一次系统触摸键盘按钮，等待 7 秒");
                }
            }
            if(!armed)continue;
            if(visible==1 && !seen){seen=now;record("handoff.open");}
            if(!seen)continue;
            if(visible==1 && !requested && !hidden && !(mode==3 && observer) &&
               now-seen>=((observer || mode==3)?1200u:3900u)){
                requested=now;
                local.request(false);
            }
            if(visible==0 && !hidden){
                hidden=now;
                record("handoff.closed",S_OK,requested?int(now-requested):-1);
                if(observer && now-seen>=1100 && focused()){
                    card=CreateWindowExW(WS_EX_NOACTIVATE|WS_EX_TOPMOST|WS_EX_TOOLWINDOW,L"STATIC",
                        L"音元盘占位 · 仅验证切换和焦点",WS_POPUP|WS_BORDER|SS_CENTER|SS_CENTERIMAGE,
                        70,320,630,95,nullptr,nullptr,GetModuleHandleW(nullptr),nullptr);
                    if(card){ShowWindow(card,SW_SHOWNOACTIVATE);record("handoff.card",S_OK,IsWindowVisible(card));}
                }
            }
            if(hidden && visible==1){
                record("handoff.reopened");
                result=L"系统键盘占用区域重新出现。";
                break;
            }
            if(now-seen>7000){
                record("handoff.end",S_OK,visible);
                result=visible==0?L"7 秒观察结束。系统键盘占用区域已清空。":
                    visible==1?L"7 秒观察结束。系统键盘仍占用屏幕区域。":L"7 秒观察结束。系统键盘状态未知。";
                break;
            }
            continue;
        }
        if(alreadyVisible)continue;
        if (!observer && !triedShow && now-start>=2000 && focused()) {
            if(visible==1){record("already-visible");break;}
            triedShow=true;
            local.request(true);
        }
        if (visible==1 && !seen)seen=now;
        if (!triedHide && focused() && (observer||triedShow) &&
            ((seen && now-seen>(observer?900u:2600u)) || now-start>(observer?5000u:6800u))) {
            triedHide=true;
            local.request(false);
        }
    }
    if(card)DestroyWindow(card);
    record("final.location",S_OK,local.visible());
    record("show.callbacks",S_OK,showing);
    record("hide.callbacks",S_OK,hiding);
    if(result && !observer){
        SetWindowTextW(host,L"观察结束 · 可手动关闭，30 秒后自动关闭");
        SetWindowTextW(instructions,result);
        record(pump(30000)?"summary.timeout":"summary.closed");
    }
}

int WINAPI wWinMain(HINSTANCE instance,HINSTANCE,PWSTR args,int) {
    unsigned long long hwnd=0,child=0;
    int mode=0;
    observer=swscanf_s(args,L"--observer %llu %llu %d",&hwnd,&child,&mode)==3;
    if(!observer && *args){
        if(wcscmp(args,L"--manual")==0)mode=1;
        else if(wcscmp(args,L"--handoff")==0)mode=2;
        else if(wcscmp(args,L"--foreground")==0)mode=3;
        else if(wcscmp(args,L"--coordinate")==0)mode=4;
        else if(wcscmp(args,L"--preview-check")==0)mode=5;
        else return 2;
    }
    if(observer){
        host=reinterpret_cast<HWND>(hwnd);edit=reinterpret_cast<HWND>(child);
        wchar_t name[80]{};
        if (!GetClassNameW(host,name,80) || wcscmp(name,L"Yime.Disposable.InputPane") || !IsChild(host,edit))return 3;
    }
    logFile=_fsopen(observer?"observer.log":"host.log","w",_SH_DENYWR);
    if(!logFile)return 4;
    winrt::init_apartment(winrt::apartment_type::single_threaded);
    WNDCLASSW cls{};
    cls.lpszClassName=L"Yime.Disposable.InputPane";cls.hInstance=instance;
    cls.lpfnWndProc=windowProc;cls.hbrBackground=GetSysColorBrush(COLOR_WINDOW);
    cls.hCursor=LoadCursorW(nullptr,IDC_ARROW);
    RegisterClassW(&cls);
    HWND window=CreateWindowExW(observer?WS_EX_NOACTIVATE|WS_EX_TOOLWINDOW:0,cls.lpszClassName,
        L"音元 · 系统触摸键盘验证",WS_OVERLAPPED|WS_CAPTION|WS_SYSMENU,70,75,630,210,
        nullptr,nullptr,instance,nullptr);
    if(!window)return 5;
    HANDLE peer=nullptr;
    HWND instructions=nullptr;
    if (!observer) {
        host=window;
        instructions=CreateWindowW(L"STATIC",mode>=4?L"正在加载音元触摸盘，测试只在本窗口内进行。":
            mode==3?L"请先收起已有系统键盘，点下方空白框。仅点一次键盘按钮，此后不要操作，等待观察结束。":
            mode==2?L"请先收起已有系统键盘，点下方空白框。就绪后点一次系统键盘按钮，等待自动结束。":
            mode==1?L"点下方空白框，再点系统键盘图标。切换输入法，观察盘面，最后关闭键盘。":
            L"正在验证系统键盘，约 11 秒后自动关闭。无需输入。",
            WS_VISIBLE|WS_CHILD,16,16,575,45,host,nullptr,instance,nullptr);
        edit=CreateWindowExW(WS_EX_CLIENTEDGE,L"EDIT",L"",WS_VISIBLE|WS_CHILD|WS_TABSTOP|ES_AUTOHSCROLL,
                            16,72,560,45,host,nullptr,instance,nullptr);
        wchar_t path[MAX_PATH]{};
        GetModuleFileNameW(nullptr,path,MAX_PATH);
        std::wstring cmd=L"\""+std::wstring(path)+L"\" --observer "+std::to_wstring(UINT_PTR(host))+
            L" "+std::to_wstring(UINT_PTR(edit))+L" "+std::to_wstring(mode);
        STARTUPINFOW si{};si.cb=sizeof(si);
        PROCESS_INFORMATION pi{};
        if(mode<4 && CreateProcessW(path,cmd.data(),nullptr,nullptr,FALSE,0,nullptr,nullptr,&si,&pi)){
            CloseHandle(pi.hThread);peer=pi.hProcess;
        }
        ShowWindow(host,SW_SHOWNORMAL);
        SetFocus(edit);
    }
    int result=0;
    if(mode>=4 && !observer)result=coordinate(instructions,mode==5);
    else run(window,mode,instructions);
    DestroyWindow(window);
    if(peer){WaitForSingleObject(peer,2500);CloseHandle(peer);}
    winrt::uninit_apartment();
    return result;
}
