// Production edit callback against memory-only TSF substitutes. No registration,
// real thread manager activation, foreground change, or user-document access.
#define YIME_TOUCH_FRONTEND_MEMORY_TEST 1
#include "../TouchFrontendEndpoint.cpp"
#include "../CompositionEditSession.h"
#include <iostream>
#include <functional>
#include <limits>
#include <vector>

static long moduleRefs = 0;
void YimeModuleAddRef() noexcept { ++moduleRefs; }
void YimeModuleRelease() noexcept { --moduleRefs; }
long YimeModuleRefCount() noexcept { return moduleRefs; }

namespace {
void check(bool ok, const char* message) { if (!ok) throw std::runtime_error(message); }
std::vector<json> diagnosticEvents;
unsigned diagnosticSinkCalls=0;
void captureDiagnostic(const char* bytes,size_t size) {
    ++diagnosticSinkCalls;
    check(size<yime::touchdiag::kMaxRecordBytes,"bounded diagnostic record");
    diagnosticEvents.push_back(json::parse(bytes,bytes+size));
}
void throwingDiagnostic(const char*,size_t) {
    ++diagnosticSinkCalls;SetLastError(ERROR_ACCESS_DENIED);
    throw std::runtime_error("test diagnostic sink failure");
}
void resetDiagnostics() { diagnosticEvents.clear();diagnosticSinkCalls=0; }
const json& diagnosticAt(const char* stage) {
    for(const auto& row:diagnosticEvents)if(row.at("stage")==stage)return row;
    throw std::runtime_error(std::string("missing diagnostic stage: ")+stage);
}
template<class T> class FakeCom : public T {
public:
    ULONG refs = 1;
    STDMETHODIMP QueryInterface(REFIID iid, void** out) override {
        if (!out) return E_POINTER; *out = nullptr;
        if (iid != __uuidof(IUnknown) && iid != __uuidof(T)) return E_NOINTERFACE;
        *out = static_cast<T*>(this); AddRef(); return S_OK;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return ++refs; }
    STDMETHODIMP_(ULONG) Release() override { return --refs; }
};
struct ShiftObservation { LONG requested, moved; };
struct WriteObservation { LONG first, last, replacementUnits; };
struct Memory {
    std::wstring text; LONG first=0, last=0; TfActiveSelEnd active=TF_AE_END;
    HRESULT write=S_OK, read=S_OK, shiftStart=S_OK, shiftEnd=S_OK, collapse=S_OK;
    LONG maxStartShift=std::numeric_limits<LONG>::max(), maxEndShift=std::numeric_limits<LONG>::max();
    ULONG maxRead=std::numeric_limits<ULONG>::max();
    unsigned writes=0,selections=0,writeCalls=0,readCalls=0,collapseCalls=0,failCollapseCall=0;
    std::vector<ShiftObservation> startShifts,endShifts;
    std::vector<WriteObservation> writeRanges;
    bool ignoreRangeExtension=false,discardDeletion=false,discardSelection=false;
    std::function<void()> afterWrite;
};
class Range final : public FakeCom<ITfRange> {
public:
    Memory& m; LONG first, last;
    Range(Memory& value, LONG a, LONG b):m(value),first(a),last(b){}
    STDMETHODIMP_(ULONG) Release() override { ULONG n=--refs; if(!n)delete this; return n; }
    STDMETHODIMP SetText(TfEditCookie cookie,DWORD,const WCHAR* value,LONG n) override {
        check(cookie==73,"write cookie"); ++m.writeCalls;if(FAILED(m.write))return m.write;
        m.writeRanges.push_back({first,last,n});
        if(n==0 && m.discardDeletion)return S_OK;
        m.text.replace(first,last-first,value,n);last=first+n;++m.writes;if(m.afterWrite)m.afterWrite();return S_OK;
    }
    STDMETHODIMP GetText(TfEditCookie,DWORD flags,WCHAR* out,ULONG max,ULONG* count) override {
        ++m.readCalls;*count=0;if(FAILED(m.read))return m.read;
        *count=std::min({max,m.maxRead,static_cast<ULONG>(last-first)});std::copy_n(m.text.data()+first,*count,out);
        if(flags&TF_TF_MOVESTART)first+=*count;
        return S_OK;
    }
    STDMETHODIMP Collapse(TfEditCookie,TfAnchor anchor) override {
        ++m.collapseCalls;if(m.failCollapseCall==m.collapseCalls)return m.collapse;
        if(anchor==TF_ANCHOR_START)last=first;else first=last;return S_OK;
    }
    STDMETHODIMP Clone(ITfRange** out) override { *out=new Range(m,first,last);return S_OK; }
    STDMETHODIMP ShiftStart(TfEditCookie,LONG n,LONG* moved,const TF_HALTCOND*) override {
        *moved=0;
        if(FAILED(m.shiftStart)){m.startShifts.push_back({n,0});return m.shiftStart;}
        const LONG limited=std::clamp(n,-m.maxStartShift,m.maxStartShift);
        LONG next=std::clamp(first+limited,0L,static_cast<LONG>(m.text.size()));*moved=next-first;
        m.startShifts.push_back({n,*moved});first=next;last=std::max(first,last);return S_OK;
    }
    STDMETHODIMP ShiftEnd(TfEditCookie,LONG n,LONG* moved,const TF_HALTCOND*) override {
        *moved=0;
        if(FAILED(m.shiftEnd)){m.endShifts.push_back({n,0});return m.shiftEnd;}
        const LONG limited=std::clamp(n,-m.maxEndShift,m.maxEndShift);
        LONG next=std::clamp(last+limited,0L,static_cast<LONG>(m.text.size()));*moved=next-last;
        m.endShifts.push_back({n,*moved});last=next;first=std::min(first,last);return S_OK;
    }
    LONG edge(ITfRange* other,TfAnchor a) { auto* r=static_cast<Range*>(other);return a==TF_ANCHOR_START?r->first:r->last; }
    STDMETHODIMP ShiftStartToRange(TfEditCookie,ITfRange* other,TfAnchor a) override {
        if(!m.ignoreRangeExtension){first=edge(other,a);last=std::max(first,last);}return S_OK;
    }
    STDMETHODIMP ShiftEndToRange(TfEditCookie,ITfRange* other,TfAnchor a) override {if(!m.ignoreRangeExtension){last=edge(other,a);first=std::min(first,last);}return S_OK;}
    STDMETHODIMP CompareStart(TfEditCookie,ITfRange* other,TfAnchor a,LONG* order) override {*order=first-edge(other,a);return S_OK;}
    STDMETHODIMP IsEmpty(TfEditCookie,BOOL* out) override {*out=first==last;return S_OK;}
    STDMETHODIMP GetFormattedText(TfEditCookie,IDataObject**) override{return E_NOTIMPL;}
    STDMETHODIMP GetEmbedded(TfEditCookie,REFGUID,REFIID,IUnknown**) override{return E_NOTIMPL;}
    STDMETHODIMP InsertEmbedded(TfEditCookie,DWORD,IDataObject*) override{return E_NOTIMPL;}
    STDMETHODIMP ShiftStartRegion(TfEditCookie,TfShiftDir,BOOL*) override{return E_NOTIMPL;}
    STDMETHODIMP ShiftEndRegion(TfEditCookie,TfShiftDir,BOOL*) override{return E_NOTIMPL;}
    STDMETHODIMP IsEqualStart(TfEditCookie,ITfRange*,TfAnchor,BOOL*) override{return E_NOTIMPL;}
    STDMETHODIMP IsEqualEnd(TfEditCookie,ITfRange*,TfAnchor,BOOL*) override{return E_NOTIMPL;}
    STDMETHODIMP CompareEnd(TfEditCookie,ITfRange* other,TfAnchor a,LONG* order) override {*order=last-edge(other,a);return S_OK;}
    STDMETHODIMP AdjustForInsert(TfEditCookie,ULONG,BOOL*) override{return E_NOTIMPL;}
    STDMETHODIMP GetGravity(TfGravity*,TfGravity*) override{return E_NOTIMPL;}
    STDMETHODIMP SetGravity(TfEditCookie,TfGravity,TfGravity) override{return E_NOTIMPL;}
    STDMETHODIMP GetContext(ITfContext**) override{return E_NOTIMPL;}
};
class WrappedView final : public FakeCom<ITfContextView> {
public:
    Memory& m;
    explicit WrappedView(Memory& mem):m(mem){}
    STDMETHODIMP GetRangeFromPoint(TfEditCookie,const POINT* p,DWORD,ITfRange** out) override {
        LONG loc=(p->y/20)*10+(std::min)(9L,p->x/10);
        *out=new Range(m,loc,loc);return S_OK;
    }
    STDMETHODIMP GetTextExt(TfEditCookie,ITfRange* r,RECT* b,BOOL* clipped) override {
        auto pos=static_cast<Range*>(r)->first;
        const LONG x=(pos%10)*10,y=(pos/10)*20;
        *b=RECT{x,y,x+1,y+20};*clipped=FALSE;return S_OK;
    }
    STDMETHODIMP GetScreenExt(RECT* r) override {*r=RECT{0,0,100,100};return S_OK;}
    STDMETHODIMP GetWnd(HWND*) override {return E_NOTIMPL;}
};
class Context final : public FakeCom<ITfContext>, public ITfInsertAtSelection {
public:
    ITfContextView* testView=nullptr;
    ITfDocumentMgr* owner=nullptr;
    DWORD staticStatus=0;
    Memory m; ComPtr<ITfEditSession> pending;
    bool supportsInsert=true, omitRange=false;
    bool normalizeActive=false, failReadback=false;
    unsigned inserts=0;
    DWORD expectedFlags=TF_ES_ASYNCDONTCARE|TF_ES_READWRITE;
    std::function<void()> afterInsertQuery;
    STDMETHODIMP QueryInterface(REFIID iid,void** out) override {
        if (!out) return E_POINTER;
        if (iid!=__uuidof(ITfInsertAtSelection)) return FakeCom::QueryInterface(iid,out);
        *out=nullptr;
        if (!supportsInsert) return E_NOINTERFACE;
        *out=static_cast<ITfInsertAtSelection*>(this);AddRef();
        if (afterInsertQuery) afterInsertQuery();
        return S_OK;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return FakeCom::AddRef(); }
    STDMETHODIMP_(ULONG) Release() override { return FakeCom::Release(); }
    STDMETHODIMP InsertTextAtSelection(TfEditCookie cookie,DWORD flags,const WCHAR* value,LONG length,ITfRange** out) override {
        check(cookie==73 && flags==0 && length>0 && out,"one-shot insertion requests its resulting range");
        *out=nullptr;++inserts;
        ComPtr<ITfRange> range;range.Attach(new Range(m,m.first,m.last));
        HRESULT hr=range->SetText(cookie,0,value,length);
        if (hr==S_OK && !omitRange) *out=range.Detach();
        return hr;
    }
    STDMETHODIMP InsertEmbeddedAtSelection(TfEditCookie,DWORD,IDataObject*,ITfRange**) override {return E_NOTIMPL;}
    DWORD status = 0; HRESULT statusResult = S_OK;
    HRESULT selectionResult=S_OK,setSelectionResult=S_OK,requestResult=S_OK,sessionResult=TF_S_ASYNC;
    ULONG selectionCount=1;bool nullSelection=false,synchronousEdit=false,writesSessionResult=true,retainUnexpectedCallback=false;
    unsigned selectionCalls=0,setSelectionCalls=0,requestCalls=0,statusCalls=0;
    std::function<void()> afterSelection, afterStatus, beforeRequestReturn;
    STDMETHODIMP RequestEditSession(TfClientId,ITfEditSession* edit,DWORD flags,HRESULT* result) override {
        check(flags==expectedFlags,"explicit read/write edit request");
        ++requestCalls;if(writesSessionResult)*result=sessionResult;
        if(SUCCEEDED(requestResult)) {
            if(synchronousEdit)*result=edit->DoEditSession(73);
            else if(sessionResult==TF_S_ASYNC)pending=edit;
        }
        if(retainUnexpectedCallback&&!synchronousEdit)pending=edit;
        if(beforeRequestReturn)beforeRequestReturn();
        return requestResult;
    }
    HRESULT drain(){auto edit=pending;pending.Reset();return edit->DoEditSession(73);}
    STDMETHODIMP GetSelection(TfEditCookie,ULONG,ULONG,TF_SELECTION* out,ULONG* count) override {
        ++selectionCalls;*out={};*count=0;
        if(failReadback && setSelectionCalls) return E_ACCESSDENIED;
        if(FAILED(selectionResult))return selectionResult;
        *count=selectionCount;
        if(selectionCount==1 && !nullSelection)out->range=new Range(m,m.first,m.last);
        out->style={m.active,FALSE};if(afterSelection)afterSelection();return selectionResult;
    }
    STDMETHODIMP SetSelection(TfEditCookie,ULONG,const TF_SELECTION* value) override {
        ++setSelectionCalls;if(FAILED(setSelectionResult))return setSelectionResult;
        if (m.discardSelection) return S_OK;
        auto* r=static_cast<Range*>(value->range);m.first=r->first;m.last=r->last;m.active=normalizeActive ? TF_AE_END : value->style.ase;++m.selections;return S_OK;
    }
    STDMETHODIMP GetStart(TfEditCookie,ITfRange** out) override {*out=new Range(m,0,0);return S_OK;}
    STDMETHODIMP GetEnd(TfEditCookie,ITfRange** out) override {LONG n=static_cast<LONG>(m.text.size());*out=new Range(m,n,n);return S_OK;}
    STDMETHODIMP InWriteSession(TfClientId,BOOL*) override{return E_NOTIMPL;}
    STDMETHODIMP GetActiveView(ITfContextView** out) override{
        if(!testView)return E_NOTIMPL;
        *out=testView;testView->AddRef();return S_OK;
    }
    STDMETHODIMP EnumViews(IEnumTfContextViews**) override{return E_NOTIMPL;}
    STDMETHODIMP GetStatus(TF_STATUS* out) override{++statusCalls;*out={};out->dwStaticFlags=staticStatus;out->dwDynamicFlags=status;if(afterStatus)afterStatus();return statusResult;}
    STDMETHODIMP GetProperty(REFGUID,ITfProperty**) override{return E_NOTIMPL;}
    STDMETHODIMP GetAppProperty(REFGUID,ITfReadOnlyProperty**) override{return E_NOTIMPL;}
    STDMETHODIMP TrackProperties(const GUID**,ULONG,const GUID**,ULONG,ITfReadOnlyProperty**) override{return E_NOTIMPL;}
    STDMETHODIMP EnumProperties(IEnumTfProperties**) override{return E_NOTIMPL;}
    STDMETHODIMP GetDocumentMgr(ITfDocumentMgr** out) override{
        *out=owner; if(!owner)return E_FAIL;owner->AddRef();return S_OK;
    }
    STDMETHODIMP CreateRangeBackup(TfEditCookie,ITfRange*,ITfRangeBackup**) override{return E_NOTIMPL;}
};
class Document final : public FakeCom<ITfDocumentMgr> {
public:
    Context context;
    WrappedView view{context.m};
    Document(){context.owner=this;}
    bool replaced=false;unsigned topQueries=0;
    HRESULT topResult=S_OK;std::function<void()> beforeTopReturn;
    STDMETHODIMP GetTop(ITfContext** out) override {
        ++topQueries;if(beforeTopReturn)beforeTopReturn();
        *out=FAILED(topResult)||replaced?nullptr:&context;if(*out)(*out)->AddRef();return topResult;
    }
    STDMETHODIMP CreateContext(TfClientId,DWORD,IUnknown*,ITfContext**,TfEditCookie*) override{return E_NOTIMPL;}
    STDMETHODIMP Push(ITfContext*) override{return E_NOTIMPL;}
    STDMETHODIMP Pop(DWORD) override{return E_NOTIMPL;}
    STDMETHODIMP GetBase(ITfContext** out) override{*out=&context;context.AddRef();return S_OK;}
    STDMETHODIMP EnumContexts(IEnumTfContexts**) override{return E_NOTIMPL;}
};
class Manager final : public FakeCom<ITfThreadMgr> {
public:
    Document document;
    Document* alternate=nullptr;
    HRESULT threadFocusResult=S_OK;BOOL threadFocused=TRUE;unsigned threadFocusQueries=0,focusQueries=0;
    HRESULT focusResult=S_OK;std::function<void()> beforeFocusReturn;
    STDMETHODIMP GetFocus(ITfDocumentMgr** out) override {
        ++focusQueries;if(beforeFocusReturn)beforeFocusReturn();
        *out=FAILED(focusResult)?nullptr:(alternate?alternate:&document);if(*out)(*out)->AddRef();return focusResult;
    }
    STDMETHODIMP Activate(TfClientId*) override{return E_NOTIMPL;}
    STDMETHODIMP Deactivate() override{return E_NOTIMPL;}
    STDMETHODIMP CreateDocumentMgr(ITfDocumentMgr**) override{return E_NOTIMPL;}
    STDMETHODIMP EnumDocumentMgrs(IEnumTfDocumentMgrs**) override{return E_NOTIMPL;}
    STDMETHODIMP SetFocus(ITfDocumentMgr*) override{return E_NOTIMPL;}
    STDMETHODIMP AssociateFocus(HWND,ITfDocumentMgr*,ITfDocumentMgr**) override{return E_NOTIMPL;}
    STDMETHODIMP IsThreadFocus(BOOL* out) override{++threadFocusQueries;*out=threadFocused;return threadFocusResult;}
    STDMETHODIMP GetFunctionProvider(REFCLSID,ITfFunctionProvider**) override{return E_NOTIMPL;}
    STDMETHODIMP EnumFunctionProviders(IEnumTfFunctionProviders**) override{return E_NOTIMPL;}
    STDMETHODIMP GetGlobalCompartment(ITfCompartmentMgr**) override{return E_NOTIMPL;}
};
class Profiles final : public FakeCom<ITfInputProcessorProfileMgr> {
public:
    TF_INPUTPROCESSORPROFILE active{};HRESULT result=S_OK;
    GUID queriedCategory{};unsigned activeQueries=0, unexpectedCalls=0;
    STDMETHODIMP GetActiveProfile(REFGUID category,TF_INPUTPROCESSORPROFILE* out) override {
        ++activeQueries;queriedCategory=category;*out=active;return result;
    }
    STDMETHODIMP ActivateProfile(DWORD,LANGID,REFCLSID,REFGUID,HKL,DWORD) override{++unexpectedCalls;return E_NOTIMPL;}
    STDMETHODIMP DeactivateProfile(DWORD,LANGID,REFCLSID,REFGUID,HKL,DWORD) override{++unexpectedCalls;return E_NOTIMPL;}
    STDMETHODIMP GetProfile(DWORD,LANGID,REFCLSID,REFGUID,HKL,TF_INPUTPROCESSORPROFILE*) override{++unexpectedCalls;return E_NOTIMPL;}
    STDMETHODIMP EnumProfiles(LANGID,IEnumTfInputProcessorProfiles**) override{++unexpectedCalls;return E_NOTIMPL;}
    STDMETHODIMP ReleaseInputProcessor(REFCLSID,DWORD) override{++unexpectedCalls;return E_NOTIMPL;}
    STDMETHODIMP RegisterProfile(REFCLSID,LANGID,REFGUID,const WCHAR*,ULONG,const WCHAR*,ULONG,ULONG,HKL,DWORD,BOOL,DWORD) override{++unexpectedCalls;return E_NOTIMPL;}
    STDMETHODIMP UnregisterProfile(REFCLSID,LANGID,REFGUID,DWORD) override{++unexpectedCalls;return E_NOTIMPL;}
};
void actualEligibilityQueries() {
    Manager manager;Profiles profiles;Eligibility state;
    state.manager=&manager;state.profiles=&profiles;
    state.clsid={0x12345678,0x1234,0x5678,{1,2,3,4,5,6,7,8}};
    state.profile={0x87654321,0x4321,0x8765,{8,7,6,5,4,3,2,1}};
    profiles.active.dwProfileType=TF_PROFILETYPE_INPUTPROCESSOR;
    profiles.active.clsid=state.clsid;profiles.active.guidProfile=state.profile;
    const auto matching=profiles.active;
    auto expect=[&](const char* reason,unsigned managerReads=1,unsigned profileReads=1){
        const auto beforeManager=manager.threadFocusQueries,beforeProfiles=profiles.activeQueries;
        check(state.query==actualEligibility,"real eligibility query remains installed");
        const auto actual=actualEligibility(state);
        if(!(reason?actual && std::string(actual)==reason:actual==nullptr))
            throw std::runtime_error(std::string("actual eligibility expected ")+(reason?reason:"ready")+", received "+(actual?actual:"ready"));
        check(manager.threadFocusQueries==beforeManager+managerReads && profiles.activeQueries==beforeProfiles+profileReads,
            "eligibility uses only required read queries");
        check(profiles.unexpectedCalls==0,"eligibility must not activate or change profiles");
        if(profileReads)check(IsEqualGUID(profiles.queriedCategory,GUID_TFCAT_TIP_KEYBOARD),"query keyboard profile category");
    };
    expect(nullptr);
    profiles.active.clsid.Data1^=1;expect("profile-inactive");profiles.active=matching;
    profiles.active.guidProfile.Data1^=1;expect("profile-inactive");profiles.active=matching;
    profiles.active.dwProfileType=TF_PROFILETYPE_KEYBOARDLAYOUT;expect("profile-inactive");profiles.active=matching;
    manager.threadFocused=FALSE;expect("thread-focus-missing",1,0);manager.threadFocused=TRUE;
    // Even a TRUE out-parameter must not turn a non-S_OK query into permission.
    manager.threadFocusResult=S_FALSE;expect("thread-focus-unavailable",1,0);
    manager.threadFocusResult=static_cast<HRESULT>(2);expect("thread-focus-unavailable",1,0);
    manager.threadFocusResult=E_FAIL;expect("thread-focus-unavailable",1,0);
    manager.threadFocusResult=E_ACCESSDENIED;expect("thread-focus-unavailable",1,0);
    manager.threadFocusResult=S_OK;
    state.manager.Reset();expect("thread-focus-unavailable",0,0);state.manager=&manager;
    profiles.result=S_FALSE;expect("profile-inactive");
    profiles.result=E_FAIL;expect("profile-unavailable");
    profiles.result=E_ACCESSDENIED;expect("profile-unavailable");profiles.result=S_OK;
    state.profiles.Reset();expect("profile-unavailable",1,0);state.profiles=&profiles;
    expect(nullptr);
}
ForegroundIdentity fakeForeground() noexcept{return {reinterpret_cast<HWND>(1),GetCurrentThreadId(),GetCurrentProcessId(),reinterpret_cast<HWND>(2),reinterpret_cast<HWND>(1)};}
const char* eligible(const Eligibility&) noexcept { return nullptr; }
const char* inactiveProfile(const Eligibility&) noexcept { return "profile-inactive"; }
const char* missingThreadFocus(const Eligibility&) noexcept { return "thread-focus-missing"; }
struct Fixture {
    Manager manager;
    std::shared_ptr<Lease> lease=std::make_shared<Lease>();
    std::shared_ptr<Eligibility> eligibility=std::make_shared<Eligibility>();
    Context& context=manager.document.context; Memory& m=context.m;
    Fixture(){eligibility->query=eligible;lease->eligibility=eligibility;lease->manager=&manager;lease->document=&manager.document;lease->context=&context;lease->window=reinterpret_cast<HWND>(1);lease->focus=reinterpret_cast<HWND>(2);lease->active=true;lease->foreground=fakeForeground;}
    void queue(std::wstring text={},std::string key={},bool extend=false){
        lease->completed=lease->attempted=false;lease->outcome=E_PENDING;
        ComPtr<ITfEditSession> edit;edit.Attach(new Edit(lease,std::move(text),key,extend));HRESULT result;
        check(context.RequestEditSession(1,edit.Get(),TF_ES_ASYNCDONTCARE|TF_ES_READWRITE,&result)==S_OK && result==TF_S_ASYNC,"async request");
        check(!lease->completed,"queue is not completion");
    }
    void apply(std::wstring text={},std::string key={},bool extend=false){queue(text,key,extend);check(context.drain()==S_OK && lease->completed && lease->outcome==S_OK,"edit completion");}
};
void edits(){
    Fixture f; f.m.text=L"left OLD right";f.m.first=5;f.m.last=8;
    f.apply(L"\x4f60\x597d");check(f.m.text==L"left \x4f60\x597d right" && f.m.first==7 && f.m.last==7,"selected Chinese replacement");
    f.apply({},"SelectAll");check(f.m.first==0 && f.m.last==13,"select all");
    f.apply(L"A\xd83d\xde00" L"B");check(f.m.first==4,"UTF16 caret");
    f.apply({},"ArrowLeft");check(f.m.first==3,"left B");
    f.apply({},"ArrowLeft");check(f.m.first==1,"left surrogate pair");
    f.apply({},"ArrowRight",true);check(f.m.first==1 && f.m.last==3 && f.m.active==TF_AE_END,"select pair");
    f.apply({},"ArrowLeft",true);check(f.m.first==1 && f.m.last==1,"shrink selection");
    f.apply({},"ArrowLeft",true);check(f.m.first==0 && f.m.last==1 && f.m.active==TF_AE_START,"cross anchor");
    f.apply({},"End");f.apply({},"Backspace");f.apply({},"Backspace");check(f.m.text==L"A","backspace surrogate pair");
    f.apply(L"\xd83d\xde00" L"B");f.apply({},"Home");f.apply({},"ArrowRight");f.apply({},"Delete");check(f.m.text==L"AB","delete surrogate pair");
    f.apply({},"Home");f.apply({},"Backspace");check(f.m.text==L"AB","document start boundary");
    check(f.lease->noOp==Lease::NoOp::DeleteBoundary,"start reports no deletion");
    f.apply({},"ArrowRight");check(f.lease->noOp==Lease::NoOp::None,"boundary belongs only to one edit");
    f.apply({},"End");f.apply({},"Delete");check(f.m.text==L"AB","document end boundary");
    check(f.lease->noOp==Lease::NoOp::DeleteBoundary,"end reports no deletion");
}
void selectionFailuresAndSelectedBackspace() {
    for(unsigned mode=0;mode<3;++mode) {
        Fixture f;f.m.text=L"keep";f.m.first=f.m.last=4;
        if(mode==0)f.context.selectionResult=TF_E_NOLOCK;
        if(mode==1)f.context.selectionCount=0;
        if(mode==2)f.context.nullSelection=true;
        f.queue({},"Backspace");
        const HRESULT expected=mode==0?TF_E_NOLOCK:E_FAIL;
        check(f.context.drain()==expected && f.lease->completed && f.lease->attempted &&
            f.lease->outcome==expected,"invalid selection completes with its failure");
        check(f.context.selectionCalls==1 && f.m.text==L"keep" && f.m.writeCalls==0 &&
            f.context.setSelectionCalls==0 && f.m.startShifts.empty(),"selection failure never moves or writes");
    }
    for(const auto active:{TF_AE_START,TF_AE_END}) {
        Fixture f;f.m.text=L"A\x4e2d" L"B";f.m.first=1;f.m.last=2;f.m.active=active;
        f.apply({},"Backspace");
        check(f.m.text==L"AB" && f.m.first==1 && f.m.last==1 && f.m.active==TF_AE_END,
            "backspace deletes exactly the selected Chinese text");
        check(f.m.writes==1 && f.m.selections==1 && f.m.startShifts.empty() &&
            f.m.endShifts.empty() && f.m.readCalls==0,"selected deletion does not probe or expand the range");
    }
}
void fourBoardEdits() {
    Fixture f;
    f.apply({},"PairBook");
    check(f.m.text==L"《》" && f.m.first==1 && f.m.last==1 && f.m.writes==1,"pair inserted once");
    f.apply(L"书");
    f.apply({},"PairBook");
    check(f.m.text==L"《书》" && f.m.first==3 && f.m.writes==2,"skip right punctuation");
    f.m.first=1; f.m.last=2;
    f.apply({},"PairRound");
    check(f.m.text==L"《（书）》" && f.m.first==3 && f.m.last==3,"wrap selected text");
    Fixture lines;
    lines.m.text=L"ab\r\ncde"; lines.m.first=lines.m.last=1;
    lines.apply({},"LineDown"); check(lines.m.first==5 && lines.m.last==5,"line down");
    lines.apply({},"LineUp"); check(lines.m.first==1 && lines.m.last==1 && !lines.m.writes,"line up");
    lines.apply({},"LineUp");check(lines.m.first==1,"first row up preserves caret");
    lines.apply({},"LineEnd");check(lines.m.first==2,"line end before CRLF");
    lines.apply({},"LineDown");check(lines.m.first==6,"down preserves column");
    lines.apply({},"LineStart");check(lines.m.first==4,"line start after CRLF");
    lines.apply({},"PageUp");check(lines.m.first==0,"short page up");
    lines.apply({},"PageDown");check(lines.m.first==7 && !lines.m.writes,"short page down");
    Fixture pages;
    for (int n=0;n<30;++n) pages.m.text+=L"abc\n";
    pages.m.first=pages.m.last=6;
    pages.apply({},"PageDown");check(pages.m.first==46,"page down is distinct from document end");
    pages.apply({},"PageUp");check(pages.m.first==6 && pages.m.selections==2 && !pages.m.writes,"one selection per page");
    check(pageRows(RECT{0,0,320,400},RECT{0,0,1,20})==19,"viewport overlap");
    check(pageRows(RECT{},RECT{})==10,"no geometry");
    Fixture wrapped;
    WrappedView view(wrapped.m); wrapped.context.testView=&view;
    wrapped.m.text=std::wstring(120,L'x');wrapped.m.first=wrapped.m.last=4;
    wrapped.apply({},"PageDown");check(wrapped.m.first==44,"wrapped page retains overlap");
    wrapped.apply({},"PageUp");check(wrapped.m.first==4,"wrapped page up");
    wrapped.apply({},"LineDown");check(wrapped.m.first==14,"wrapped next row");
    wrapped.apply({},"LineStart");check(wrapped.m.first==10,"wrapped home");
    wrapped.apply({},"LineStart");check(wrapped.m.first==10,"repeated home stays on row");
    wrapped.apply({},"LineEnd");check(wrapped.m.first==19,"wrapped end");
    wrapped.apply({},"LineUp");check(wrapped.m.first==9 && !wrapped.m.writes,"wrapped previous row");
    Fixture scalar;
    scalar.m.text=L"xy\n\xd83d\xde00" L"z\nq";
    scalar.m.first=scalar.m.last=1;
    scalar.apply({},"LineDown");check(scalar.m.first==5,"down skips surrogate pair");
    scalar.apply({},"LineDown");check(scalar.m.first==8,"column measured in scalars");
    Fixture refused;
    refused.m.maxEndShift=0;
    refused.queue({},"PairASCII");
    check(FAILED(refused.context.drain()) && refused.m.writes==1 && !refused.m.selections,"no replay after paired caret failure");
}
void limitedRangeCharacterization() {
    // Characterize the existing BMP behavior without treating host limitations as
    // successful deletion or changing the production range/Unicode policy.
    for(const bool back:{true,false}) {
        Fixture zero;zero.m.text=L"AB";zero.m.first=zero.m.last=back?2:0;
        zero.m.maxStartShift=zero.m.maxEndShift=0;
        zero.queue({},back?"Backspace":"Delete");
        check(zero.context.drain()==E_UNEXPECTED,"blocked movement away from boundary is not success");
        const auto& shifts=back?zero.m.startShifts:zero.m.endShifts;
        check(shifts.size()==2 && shifts[0].requested==(back?-2:2) && shifts[0].moved==0 &&
            shifts[1].requested==(back?-1:1) && shifts[1].moved==0,"zero movement is visible at both range steps");
        check(zero.m.text==L"AB" && zero.m.writeCalls==0 && zero.m.writes==0 && zero.m.selections==0,
            "blocked movement cannot write or change selection");

        Fixture lost;lost.m.text=L"AB";lost.m.first=lost.m.last=1;lost.m.ignoreRangeExtension=true;
        lost.queue({},back?"Backspace":"Delete");
        check(lost.context.drain()==E_UNEXPECTED && lost.m.text==L"AB" && lost.m.writeCalls==0 &&
            lost.m.selections==0,"lost final range fails before either direction can write");

        Fixture shortMove;shortMove.m.text=L"ABC";shortMove.m.first=shortMove.m.last=back?3:0;
        shortMove.m.maxStartShift=shortMove.m.maxEndShift=1;
        shortMove.apply({},back?"Backspace":"Delete");
        const auto& shortShifts=back?shortMove.m.startShifts:shortMove.m.endShifts;
        check(shortShifts.size()==2 && shortShifts[0].requested==(back?-2:2) &&
            shortShifts[0].moved==(back?-1:1),"probe may return fewer units than requested");
        check(shortMove.m.text==(back?L"AB":L"BC") && shortMove.m.writes==1,
            "short BMP probe retains existing single-unit deletion");

        for(const ULONG readLimit:{0UL,1UL}) {
            Fixture shortRead;shortRead.m.text=L"ABC";shortRead.m.first=shortRead.m.last=back?3:0;
            shortRead.m.maxRead=readLimit;shortRead.apply({},back?"Backspace":"Delete");
            const auto& readShifts=back?shortRead.m.startShifts:shortRead.m.endShifts;
            check(shortRead.m.readCalls==1 && readShifts.size()==2 && readShifts[1].requested==(back?-1:1),
                "short or empty probe text currently chooses one UTF16 unit");
            check(shortRead.m.text==(back?L"AB":L"BC"),"BMP short-read characterization is not a surrogate-pair guarantee");
        }
    }
    for(const bool readFailure:{false,true}) {
        Fixture f;f.m.text=L"keep";f.m.first=f.m.last=4;
        if(readFailure)f.m.read=TF_E_NOLOCK;else f.m.shiftStart=TF_E_DISCONNECTED;
        f.queue({},"Backspace");
        const HRESULT expected=readFailure?TF_E_NOLOCK:TF_E_DISCONNECTED;
        check(f.context.drain()==expected && f.lease->completed && f.m.text==L"keep" &&
            f.m.writeCalls==0 && f.context.setSelectionCalls==0,"range/read error cannot reach a write");
    }
}
void diagnosticsAreOptionalAndContentFree() {
    const std::wstring secret=L"PRIVATE_DOCUMENT_SENTINEL_7f91";
    resetDiagnostics();Fixture disabled;
    disabled.lease->diagnostic.sink=captureDiagnostic;
    check(!disabled.lease->diagnostic.enabled,"edit diagnostics default to disabled");
    disabled.apply(secret);
    check(diagnosticSinkCalls==0 && diagnosticEvents.empty() && disabled.m.text==secret,
        "disabled diagnostics emit nothing while normal edits succeed");

    resetDiagnostics();Fixture enabled;
    enabled.lease->diagnostic.enabled=true;enabled.lease->diagnostic.sink=captureDiagnostic;
    enabled.lease->diagnostic.instanceId=19;enabled.lease->diagnostic.sequence=23;
    enabled.lease->diagnostic.generation=29;
    enabled.apply(secret);
    check(!diagnosticEvents.empty() && enabled.m.text==secret && enabled.m.writes==disabled.m.writes &&
        enabled.m.selections==disabled.m.selections && enabled.context.selectionCalls==disabled.context.selectionCalls &&
        enabled.context.statusCalls==disabled.context.statusCalls && enabled.manager.focusQueries==disabled.manager.focusQueries &&
        enabled.manager.document.topQueries==disabled.manager.document.topQueries,
        "enabling observation must not add TSF queries or change the edit");
    for(const auto& row:diagnosticEvents) {
        check(row.size()==18 && row.at("schema")=="18u-touch-frontend-edit-diagnostic-v1" &&
            row.at("instanceId")==19 && row.at("sequence")==23 && row.at("generation")==29,
            "diagnostics retain their separate fixed numeric correlation schema");
        check(row.dump().find("PRIVATE_DOCUMENT_SENTINEL_7f91")==std::string::npos,
            "diagnostics never contain the input or document text");
        for(auto it=row.begin();it!=row.end();++it)
            if(it.value().is_string())check(it.key()=="schema" || it.key()=="stage" || it.key()=="action",
                "diagnostic strings are fixed schema/stage/action names only");
    }
    for(const auto stage:{"QueryInsertInterface","InsertTextAtSelection","Collapse","SetSelection","Complete"}) {
        const auto& row=diagnosticAt(stage);
        check(row.at("hrKnown")==true && row.at("hr")==0,"S_OK must be an observed result, not a missing HRESULT");
    }

    resetDiagnostics();Fixture throwing;throwing.lease->diagnostic.enabled=true;
    throwing.lease->diagnostic.sink=throwingDiagnostic;SetLastError(ERROR_INVALID_HANDLE);
    throwing.apply(secret);
    check(diagnosticSinkCalls>0 && throwing.m.text==secret && throwing.m.writes==1 && throwing.m.selections==1 &&
        GetLastError()==ERROR_INVALID_HANDLE,"throwing diagnostic sink cannot alter the edit or thread last-error state");
}
void diagnosticsDescribeLimitedRanges() {
    for(const LONG limit:{0L,1L}) {
        resetDiagnostics();Fixture f;f.m.text=L"ABC";f.m.first=f.m.last=3;f.m.maxStartShift=limit;
        f.lease->diagnostic.enabled=true;f.lease->diagnostic.sink=captureDiagnostic;
        f.queue({},"Backspace");
        check(f.context.drain()==(limit ? S_OK : E_UNEXPECTED) && f.m.writeCalls==(limit ? 1U : 0U),
            "diagnostics retain blocked movement failure and successful short movement");
        if (!limit) check(diagnosticAt("CompareBoundary").at("actual")!=0,
            "blocked movement away from the boundary is observable");
        const auto& probe=diagnosticAt("ProbeShift");
        const auto& final=diagnosticAt("StepShift");
        check(probe.at("requested")==-2 && probe.at("actual")==-limit && probe.at("hrKnown")==true &&
            probe.at("hr")==0 && final.at("requested")==-1 && final.at("actual")==-limit,
            "zero and short range movements remain distinct from HRESULT success");
        check(diagnosticAt("ProbeText").at("count")==limit,
            "probe text length describes what the substitute actually returned");
    }
    resetDiagnostics();Fixture shortRead;shortRead.m.text=L"ABC";shortRead.m.first=shortRead.m.last=3;shortRead.m.maxRead=1;
    shortRead.lease->diagnostic.enabled=true;shortRead.lease->diagnostic.sink=captureDiagnostic;
    shortRead.apply({},"Backspace");
    check(diagnosticAt("ProbeShift").at("actual")==-2 && diagnosticAt("ProbeText").at("count")==1 &&
        diagnosticAt("StepShift").at("requested")==-1,"short read is separately observable from short movement");

    resetDiagnostics();Fixture failed;failed.m.text=L"keep";failed.context.selectionResult=TF_E_NOLOCK;
    failed.lease->diagnostic.enabled=true;failed.lease->diagnostic.sink=captureDiagnostic;
    failed.queue({},"Backspace");check(failed.context.drain()==TF_E_NOLOCK,"diagnosed selection failure");
    check(diagnosticAt("GetSelection").at("hrKnown")==true &&
        diagnosticAt("GetSelection").at("hr")==static_cast<uint32_t>(TF_E_NOLOCK) &&
        diagnosticAt("Complete").at("hr")==static_cast<uint32_t>(TF_E_NOLOCK) && failed.m.writeCalls==0,
        "failed API and final callback retain the original HRESULT without writing");
}
ForegroundIdentity changingIdentity{};
ForegroundIdentity changedForeground() noexcept { return changingIdentity; }
void focusedChildLease() {
    Fixture f;
    // The root HWND is only an identity/ancestry anchor. Endpoint ownership
    // follows the child focus thread, not the root's window thread.
    changingIdentity=fakeForeground(); f.lease->foreground=changedForeground;
    check(f.lease->valid(), "focused child lease");
    f.apply(L"child");
    changingIdentity.focus=reinterpret_cast<HWND>(3);
    check(std::string(f.lease->rejection())=="focus-changed", "same-thread focus replacement");
    f.queue(L"wrong"); check(f.context.drain()==E_ABORT && f.m.text==L"child", "no cross-control edit");
    changingIdentity=fakeForeground(); changingIdentity.thread++;
    check(std::string(f.lease->rejection())=="focus-owner-mismatch", "foreign focus thread");
    changingIdentity=fakeForeground(); changingIdentity.process++;
    check(!f.lease->valid(), "foreign focus process");
    changingIdentity=fakeForeground(); changingIdentity.root=reinterpret_cast<HWND>(9);
    check(!f.lease->valid(), "unrelated foreground ancestry");
    changingIdentity=fakeForeground(); changingIdentity.window=reinterpret_cast<HWND>(9);
    check(!f.lease->valid(), "foreground changed");
}
void failures(){
    Fixture f;f.m.text=L"keep";f.queue(L"new");check(f.m.text==L"keep" && f.m.writes==0,"queued must not write");
    f.lease->active=false;check(f.context.drain()==E_ABORT && !f.lease->attempted && f.m.text==L"keep","revoked callback");
    f.lease->active=true;f.manager.document.replaced=true;f.queue(L"new");check(f.context.drain()==E_ABORT && f.m.text==L"keep","replaced context");
    f.manager.document.replaced=false;f.m.write=E_ACCESSDENIED;f.queue(L"new");check(f.context.drain()==E_ACCESSDENIED && f.lease->completed && f.m.text==L"keep" && f.m.writes==0,"failed write");
    f.m.write=S_OK;f.queue(L"new");auto old=f.lease;old->active=false;f.lease.reset();check(f.context.drain()==E_ABORT && f.m.text==L"keep","callback after owner release");
}
void reentrantRevocation(){
    Fixture f;f.m.text=L"keep";f.m.afterWrite=[&]{f.lease->active=false;};f.queue(L"new");
    check(f.context.drain()==E_ABORT && f.lease->attempted && f.lease->completed,"reentrant invalidation outcome");
    check(f.m.writes==1 && f.m.selections==0 && f.m.text==L"newkeep","do not select or replay after reentrant revocation");
}
json identityRequest(const SessionIdentity& identity) {
    return {{"activationId",identity.activationId},{"generation",identity.generation}};
}
void readonlyStatusAndEpochs() {
    Fixture f; SessionIdentity identity;identity.activationId="activation-a";
    check(identity.advance(),"fresh binding generation");
    const auto request=identityRequest(identity);const auto generation=identity.generation;
    f.m.text=L"untouched";
    check(sessionRejection(identity,f.lease,request)==nullptr,"ready status");
    check(identity.generation==generation && f.lease->active && !f.lease->attempted && !f.lease->completed &&
        f.m.text==L"untouched" && f.m.writes==0 && f.m.selections==0 && !f.context.pending,"status does not mutate or queue");
    check(identity.advance(),"revocation generation");f.lease->active=false;
    check(std::string(sessionRejection(identity,f.lease,request))=="stale-generation","stale action/status identity");
    auto current=identityRequest(identity);
    check(std::string(sessionRejection(identity,f.lease,current))=="lease-inactive" && !f.lease->active,
        "status cannot reactivate old lease");
    current["activationId"]="older-activation";
    check(std::string(sessionRejection(identity,f.lease,current))=="stale-activation","activation ABA rejected");
    check(f.m.writes==0 && f.m.selections==0 && f.m.text==L"untouched","stale requests never edit");
    identity.generation=UINT64_MAX-1;check(identity.advance() && identity.generation==UINT64_MAX,"last generation");
    check(!identity.advance() && identity.generation==UINT64_MAX && identity.exhausted,"generation never wraps");
    check(std::string(identity.rejection(identityRequest(identity)))=="generation-exhausted","exhaustion fails closed");
}
void eligibilityRevokesDelayedEdits() {
    Fixture f;f.m.text=L"keep";
    auto deny=[&](const char* reason){
        f.queue(L"wrong");check(std::string(f.lease->rejection())==reason,"eligibility reason");
        check(f.context.drain()==E_ABORT && !f.lease->attempted && f.m.text==L"keep" && f.m.writes==0,
            "eligibility checked at actual callback");
    };
    f.eligibility->query=inactiveProfile;deny("profile-inactive");
    f.eligibility->query=missingThreadFocus;deny("thread-focus-missing");
    f.eligibility->query=eligible;f.eligibility->threadFocused=false;deny("thread-focus-missing");
    f.eligibility->threadFocused=true;f.eligibility->keyFocused=false;deny("key-focus-missing");
    f.eligibility->keyFocused=true;f.context.status=TS_SD_READONLY;deny("context-read-only");
    f.context.status=TS_SD_LOADING;deny("context-loading");
    f.context.status=0;f.context.statusResult=TF_E_DISCONNECTED;deny("context-status-unavailable");
    f.context.statusResult=S_FALSE;deny("context-status-unavailable");
    f.context.statusResult=S_OK;f.eligibility->alive=false;deny("activation-ended");
}
void newBindingDoesNotReviveOldCallback() {
    Fixture f;SessionIdentity identity;identity.activationId="same-activation";identity.advance();
    const auto oldRequest=identityRequest(identity);
    f.m.text=L"keep";f.queue(L"old");auto old=f.lease;
    old->active=false;identity.advance(); // A -> B -> A, even with identical final HWND/context.
    f.lease=std::make_shared<Lease>(*old);f.lease->active=true;identity.advance();
    check(std::string(sessionRejection(identity,f.lease,oldRequest))=="stale-generation","old candidate cannot target new binding");
    check(f.context.drain()==E_ABORT && !old->attempted && f.m.text==L"keep","old queued edit stays revoked after rebind");
    check(sessionRejection(identity,f.lease,identityRequest(identity))==nullptr,"new binding is independently ready");
    f.apply(L"fresh");check(f.m.text==L"freshkeep" && f.m.writes==1,"only fresh explicit input writes");
}
void selectionReadReentrancy() {
    Fixture f;f.m.text=L"keep";f.context.afterSelection=[&]{f.lease->active=false;};
    f.m.first=f.m.last=4;f.queue({},"Backspace");
    check(f.context.drain()==E_ABORT && f.m.text==L"keep" && f.m.writes==0,
        "reentrant selection read cannot write after revocation");
    Fixture insert;insert.context.afterInsertQuery=[&]{insert.lease->active=false;};
    insert.queue(L"wrong");
    check(insert.context.drain()==E_ABORT && insert.context.inserts==0 && insert.m.writeCalls==0,
        "insertion interface query cannot outlive its lease");
    Fixture status;status.m.text=L"keep";status.context.afterStatus=[&]{status.lease->active=false;};
    status.queue(L"wrong");check(status.context.drain()==E_ABORT && !status.lease->attempted && status.m.writes==0,
        "reentrant status revocation cannot pass validation");
}
struct DispatcherFixture {
    Manager manager;
    std::shared_ptr<Eligibility> eligibility=std::make_shared<Eligibility>();
    std::shared_ptr<TouchFrontendEndpoint::Impl> endpoint;
    Context& context=manager.document.context;Memory& m=context.m;
    uint64_t sequence=0, boundGeneration=0;std::string activation;
    DispatcherFixture() {
        eligibility->query=eligible;
        endpoint=std::make_shared<TouchFrontendEndpoint::Impl>(&manager,1,eligibility,"memory-activation",fakeForeground);
        endpoint->legacyFixture=true; // preserve R4 counterexamples, never enabled on the pipe
    }
    void send(const char* operation,json fields=json::object()) {
        json request{{"version",2},{"sequence",++sequence},{"operation",operation}};
        if(std::string(operation)!="bind32r2"){request["activationId"]=activation;request["generation"]=boundGeneration;}
        for(auto it=fields.begin();it!=fields.end();++it)request[it.key()]=it.value();
        endpoint->memoryResponse=nullptr;endpoint->input=request.dump()+"\n";endpoint->dispatch();
    }
    void bind() {
        send("bind32r2",{{"window",uint64_t(1)},{"focus",uint64_t(2)}});
        expect("bound32r2",true,1);activation=endpoint->memoryResponse.at("activationId").get<std::string>();
        boundGeneration=endpoint->memoryResponse.at("generation").get<uint64_t>();
    }
    void expect(const char* outcome,bool ok,uint64_t expectedSequence,const char* reason=nullptr, int caller=__builtin_LINE()) {
        const auto& r=endpoint->memoryResponse;
        if (!r.is_object() || r.size()!=(reason?8:7)) {
            std::cerr<<"v2 shape at "<<caller<<" expected "<<outcome<<" got "<<r.dump()<<std::endl;
            throw std::runtime_error("exact v2 response shape");
        }
        if (!(r.at("version")==2 && r.at("sequence")==expectedSequence && r.at("ok")==ok &&
            r.at("outcome")==outcome && r.at("retryAllowed")==false)) {
            std::cerr<<"v2 expectation at "<<caller<<" seq="<<expectedSequence<<" ok="<<ok
                     <<" outcome="<<outcome<<" got "<<r.dump()<<std::endl;
            throw std::runtime_error("v2 response contract");
        }
        check(r.at("activationId")=="memory-activation" && r.at("generation").is_number_unsigned() &&
            r.at("generation").get<uint64_t>()>0,"response activation and generation");
        check(reason?r.at("reason")==reason:!r.contains("reason"),"response fixed reason");
    }
    void edit(){send("edit",{{"text","new"},{"key",""},{"extend",false}});}
    void backspace(){send("edit",{{"text",""},{"key","Backspace"},{"extend",false}});}
};
void terminalChecks() {
    DispatcherFixture f;
    f.context.synchronousEdit=true;
    f.bind();
    f.send("terminal"); f.expect("unverified",false,2);
    const std::string id="0123456789abcdef0123456789abcdef";
    f.send("edit",{{"text","new"},{"key",""},{"extend",false},{"recoveryId",id}});
    f.endpoint->tick(); f.expect("applied",true,3);
    auto original=f.m.text;
    f.endpoint->closePipe(); f.sequence=0; f.bind();
    f.send("terminal"); f.expect(("final-v2-"+id).c_str(),true,2);
    check(f.m.text==original,"no replay");
    f.endpoint->receipt->focus=reinterpret_cast<HWND>(66);
    f.send("terminal"); f.expect("unverified",false,3);
    f.endpoint->receipt->focus=reinterpret_cast<HWND>(2);
    f.endpoint->receipt->context.Reset();
    f.send("terminal"); f.expect("unverified",false,4);
}
void singleParagraphEnter() {
    const json enter{{"text",""},{"key","Enter"},{"extend",false}};
    for (bool sync : {false,true}) {
        DispatcherFixture f;f.context.synchronousEdit=sync;
        f.m.text=L"甲旧乙";f.m.first=1;f.m.last=2;f.bind();
        auto verify=[&](const wchar_t* expected,LONG caret,unsigned count) {
            if (!sync) {
                check(f.context.pending && f.m.writes==count-1 && f.endpoint->memoryResponse.is_null(),
                    "pending paragraph edit must not write or acknowledge");
                check(f.context.drain()==S_OK,"paragraph callback");
            }
            f.endpoint->tick();f.expect("applied",true,count+1);
            check(f.m.text==expected && f.m.first==caret && f.m.last==caret &&
                f.m.writes==count && f.context.inserts==count && f.m.selections==count &&
                f.endpoint->identity.generation==f.boundGeneration,"one paragraph per Enter and exact caret");
        };
        f.send("edit",enter);verify(L"甲\r乙",2,1);
        f.send("edit",enter);verify(L"甲\r\r乙",3,2);
        f.send("edit",{{"text",u8"新"},{"key",""},{"extend",false}});verify(L"甲\r\r新乙",4,3);
    }
    DispatcherFixture failed;failed.bind();failed.context.setSelectionResult=E_FAIL;
    failed.send("edit",enter);
    check(failed.context.drain()==E_FAIL,"paragraph caret failure");
    failed.endpoint->tick();failed.expect("unknown",false,2);
    check(failed.m.text==L"\r" && failed.context.inserts==1 && failed.endpoint->closeAfterWrite,
        "uncertain paragraph edit must not replay");
}
void continuousConfirmedText() {
    for (const bool sync : {false,true}) {
        DispatcherFixture f;f.context.synchronousEdit=sync;
        f.m.text=L"甲旧乙";f.m.first=1;f.m.last=2;f.bind();
        const auto generation=f.boundGeneration;
        auto verify=[&](const wchar_t* expected,LONG caret,unsigned writes) {
            if (!sync) {
                check(!f.endpoint->memoryResponse.is_object() && f.context.pending &&
                    f.m.writes==writes-1,"no premature receipt or mutation");
                check(f.context.drain()==S_OK,"commit callback");
            }
            f.endpoint->tick();f.expect("applied",true,writes+1);
            f.endpoint->tick();
            check(f.m.text==expected && f.m.first==caret && f.m.last==caret &&
                f.m.writes==writes && f.m.selections==writes && f.endpoint->identity.generation==generation,
                "exact text, selection and mutation count across consecutive inputs");
        };
        auto commit=[&](const char* value) {
            f.send("edit",{{"text",value},{"key",""},{"extend",false}});
        };
        commit(u8"新");verify(L"甲新乙",2,1);
        commit(u8"字");verify(L"甲新字乙",3,2);
        commit(u8"字");verify(L"甲新字字乙",4,3);
        commit(u8" A，😀");verify(L"甲新字字 A，😀乙",9,4);
        f.backspace();verify(L"甲新字字 A，乙",7,5);
        commit(u8"好");verify(L"甲新字字 A，好乙",8,6);
        check(f.context.inserts==5 && f.context.selectionCalls==1,
            "all text uses live insertion, only deletion needs the old selection");
    }
    for (unsigned mode=0;mode<5;++mode) {
        DispatcherFixture f;f.context.synchronousEdit=true;f.bind();
        if (mode==0) f.context.supportsInsert=false;
        if (mode==1) f.m.write=E_ACCESSDENIED;
        if (mode==2) f.context.omitRange=true;
        if (mode==3) { f.m.failCollapseCall=1;f.m.collapse=TF_E_NOLOCK; }
        if (mode==4) f.context.setSelectionResult=TF_E_DISCONNECTED;
        f.edit();f.endpoint->tick();f.expect("unknown",false,2);
        f.endpoint->tick();
        check(f.endpoint->closeAfterWrite && f.context.inserts==(mode?1U:0U) &&
            f.m.writeCalls==f.context.inserts && f.m.text==(mode>=2?L"new":L"") &&
            f.m.selections==0,"no fallback or replay on missing interface or uncertain commit");
    }
}
void dispatcherRequestCompletionPaths() {
    for(unsigned mode=0;mode<3;++mode) {
        DispatcherFixture f;f.m.text=L"keep";f.bind();
        if(mode==0)f.context.requestResult=E_ACCESSDENIED;
        if(mode==1)f.context.sessionResult=TF_E_NOLOCK;
        if(mode==2)f.context.sessionResult=S_OK; // No callback: success alone is not completion.
        f.backspace();
        const HRESULT expected=mode==0?E_ACCESSDENIED:mode==1?TF_E_NOLOCK:E_UNEXPECTED;
        check(f.context.requestCalls==1 && !f.context.pending && !f.endpoint->lease->attempted &&
            f.endpoint->lease->completed && f.endpoint->lease->outcome==expected,
            "request/session failure cannot masquerade as callback completion");
        f.endpoint->tick();f.expect("edit-not-sent",false,2);
        check(f.endpoint->closeAfterWrite && !f.endpoint->lease->active && f.m.writeCalls==0 && f.context.selectionCalls==0 &&
            f.m.text==L"keep","no callback means no document access or retry");
    }
    DispatcherFixture late;late.m.text=L"keep";late.bind();
    late.context.requestResult=E_ACCESSDENIED;late.context.retainUnexpectedCallback=true;late.backspace();
    check(late.context.pending && !late.endpoint->lease->attempted,"unexpected callback retained by fixture");
    late.endpoint->tick();late.expect("edit-not-sent",false,2);
    check(!late.endpoint->lease->active && late.context.drain()==E_ABORT && late.m.writeCalls==0 && late.m.text==L"keep",
          "no-write receipt revokes before late callback, preventing a stale mutation");

    DispatcherFixture immediate;immediate.m.text=L"AB";immediate.m.first=immediate.m.last=2;immediate.bind();
    immediate.context.synchronousEdit=true;immediate.backspace();
    check(!immediate.context.pending && immediate.endpoint->lease->completed && immediate.m.text==L"A",
        "synchronous callback can apply one edit");
    immediate.endpoint->tick();immediate.expect("applied",true,2);
    check(immediate.m.writes==1,"synchronous acknowledgement does not execute twice");

    DispatcherFixture waiting;waiting.m.text=L"keep";waiting.bind();waiting.backspace();
    waiting.endpoint->tick();waiting.endpoint->tick();
    check(waiting.endpoint->memoryResponse.is_null() && waiting.context.pending &&
        !waiting.endpoint->lease->completed && !waiting.endpoint->lease->attempted && waiting.m.writeCalls==0,
        "TF_S_ASYNC remains pending until the actual callback");
    waiting.endpoint->invalidate();
    check(waiting.context.drain()==E_ABORT && !waiting.endpoint->lease->attempted,
        "focus revocation while queued prevents the delayed callback from editing");
    waiting.endpoint->tick();waiting.expect("edit-not-sent",false,2);
    check(waiting.m.text==L"keep" && waiting.m.writeCalls==0 && waiting.endpoint->closeAfterWrite,
        "revoked pending edit stops without replay");
}
void requestReturnReentrancyKeepsOriginalLease() {
    enum class RequestKind { Queued, Synchronous, Failed };
    enum class Reentry { Close, Timeout, Rebind };
    for(const bool diagnostics:{false,true})
        for(const auto kind:{RequestKind::Queued,RequestKind::Synchronous,RequestKind::Failed})
            for(const auto reentry:{Reentry::Close,Reentry::Timeout,Reentry::Rebind}) {
                resetDiagnostics();DispatcherFixture f;f.m.text=L"keep";f.m.first=f.m.last=4;f.bind();
                f.endpoint->lease->diagnostic.enabled=diagnostics;
                f.endpoint->lease->diagnostic.sink=captureDiagnostic;
                // Do not keep an extra strong reference that could conceal a
                // use-after-free when RequestEditSession releases the old binding.
                std::weak_ptr<Lease> original=f.endpoint->lease;
                const auto generation=f.boundGeneration;
                f.context.synchronousEdit=kind==RequestKind::Synchronous;
                if(kind==RequestKind::Failed){f.context.requestResult=E_ACCESSDENIED;f.context.writesSessionResult=false;}
                unsigned reentries=0;json reboundReceipt;
                f.context.beforeRequestReturn=[&] {
                    ++reentries;
                    if(reentry==Reentry::Close)f.endpoint->closePipe();
                    else if(reentry==Reentry::Timeout){f.endpoint->deadline=1;f.endpoint->tick();}
                    else {f.endpoint->listen();f.sequence=0;f.bind();reboundReceipt=f.endpoint->memoryResponse;}
                    const auto old=original.lock();
                    check(old && !old->active,"original request lease survives reentrant teardown and stays revoked");
                };
                f.backspace();f.context.beforeRequestReturn={};
                const unsigned expectedWrites=kind==RequestKind::Synchronous?1U:0U;
                check(reentries==1 && f.context.requestCalls==1 && f.m.writes==expectedWrites &&
                    f.m.text==(expectedWrites?L"kee":L"keep"),
                    "request-return reentrancy preserves only edits already completed before revocation");
                if(diagnostics) {
                    const auto& row=diagnosticAt("RequestEditSession");
                    check(row.at("sequence")==2 && row.at("generation")==generation &&
                        row.at("hr")==static_cast<uint32_t>(kind==RequestKind::Failed?E_ACCESSDENIED:S_OK),
                        "request-return diagnostics still describe the original lease and request");
                    if(reentry==Reentry::Timeout)check(diagnosticAt("Timeout").at("sequence")==2,
                        "production tick timeout triggers the reentrant listen path");
                } else check(diagnosticSinkCalls==0,"disabled diagnostics stay silent during reentrant teardown");
                if(kind==RequestKind::Queued) {
                    const auto old=original.lock();
                    check(old && !old->attempted && f.context.pending && f.context.drain()==E_ABORT &&
                        old->completed && old->outcome==E_ABORT && !old->attempted,
                        "old queued callback cannot write after request-return revocation");
                } else check(!f.context.pending,"synchronous and failed requests leave no queued callback");
                f.endpoint->tick();f.endpoint->tick();
                check(f.m.writes==expectedWrites && f.context.requestCalls==1,"retired request is never replayed");
                if(reentry==Reentry::Rebind) {
                    check(f.endpoint->lease && f.endpoint->lease->active && !f.endpoint->lease->attempted &&
                        !f.endpoint->lease->completed && f.endpoint->lease->outcome==E_PENDING &&
                        f.boundGeneration>generation && f.endpoint->memoryResponse==reboundReceipt,
                        "old request return and callback cannot change the new lease or bind receipt");
                    f.context.requestResult=S_OK;f.context.writesSessionResult=true;f.context.synchronousEdit=false;
                    f.edit();check(f.context.drain()==S_OK,"fresh input on reentrant binding");
                    f.endpoint->tick();f.expect("applied",true,2);
                    check(f.m.writes==expectedWrites+1 && f.context.requestCalls==2,
                        "only a fresh explicit action may edit the new binding");
                } else check(!f.endpoint->lease && f.endpoint->memoryResponse.is_null(),
                    "teardown cannot publish an old edit receipt into a retired connection");
            }
}
void statusQueryReentrancyKeepsOriginalObservation() {
    enum class Operation { Edit, Status, Bind, Poll };
    struct Case { Operation operation;bool rebind;HRESULT result; };
    const Case cases[]={
        {Operation::Edit,false,E_ACCESSDENIED},{Operation::Edit,true,E_ACCESSDENIED},
        {Operation::Edit,false,S_OK},{Operation::Status,true,E_ACCESSDENIED},
        {Operation::Bind,true,E_ACCESSDENIED},{Operation::Poll,true,E_ACCESSDENIED}
    };
    for(const bool diagnostics:{false,true})for(const auto& sample:cases) {
        resetDiagnostics();DispatcherFixture f;f.m.text=L"keep";f.m.first=f.m.last=4;
        if(sample.operation!=Operation::Bind) {
            f.bind();f.endpoint->lease->diagnostic.enabled=diagnostics;
            f.endpoint->lease->diagnostic.sink=captureDiagnostic;
        }
        if(sample.operation==Operation::Poll) {
            // A completed synchronous edit has released its ITfEditSession, so
            // the polling lease must survive through the observer's own snapshot.
            f.context.synchronousEdit=true;f.backspace();f.context.synchronousEdit=false;
            check(!f.context.pending && f.endpoint->lease->completed,"poll follows completed synchronous edit");
            resetDiagnostics();
        }
        std::weak_ptr<Lease> original;uint64_t generation=0;
        bool reentered=false,retained=false;json reboundReceipt;
        f.context.afterStatus=[&] {
            if(reentered)return;reentered=true;original=f.endpoint->lease;
            generation=f.endpoint->identity.generation;
            f.endpoint->lease->diagnostic.enabled=diagnostics;
            f.endpoint->lease->diagnostic.sink=captureDiagnostic;
            if(sample.rebind){f.endpoint->listen();f.sequence=0;f.bind();reboundReceipt=f.endpoint->memoryResponse;}
            else f.endpoint->closePipe();
            {const auto old=original.lock();retained=old && !old->active;}
            // The inner bind must see the original S_OK status. The outer host
            // callback then returns this case's result from the same fake method.
            f.context.statusResult=sample.result;
        };
        if(sample.operation==Operation::Edit)f.backspace();
        else if(sample.operation==Operation::Status)f.send("status");
        else if(sample.operation==Operation::Bind)f.send("bind32r2",{{"window",uint64_t(1)},{"focus",uint64_t(2)}});
        else f.endpoint->tick();
        f.context.afterStatus={};f.context.statusResult=S_OK;
        const unsigned priorWrites=sample.operation==Operation::Poll?1U:0U;
        check(reentered && retained && original.expired() && !f.context.pending &&
            f.context.requestCalls==priorWrites && f.m.writes==priorWrites && f.m.text==(priorWrites?L"kee":L"keep"),
            "host status teardown retains only the old observation and never starts or repeats an edit");
        if(diagnostics && sample.operation==Operation::Edit) {
            const auto& status=diagnosticAt("Status");const auto& rejection=diagnosticAt("Lease");
            check(status.at("sequence")==2 && status.at("generation")==generation && status.at("hrKnown")==true &&
                status.at("hr")==static_cast<uint32_t>(sample.result) && rejection.at("sequence")==2 &&
                rejection.at("generation")==generation && rejection.at("value")==0 &&
                rejection.at("value2")==(FAILED(sample.result)?16:7),
                "post-reentrancy status and rejection diagnostics belong to the old request");
        }
        for(const auto& row:diagnosticEvents) {
            check(row.at("stage")!="RequestEditSession" && row.at("stage")!="Reply",
                "replaced validation cannot request an edit or publish an old reply");
            if(sample.operation==Operation::Poll)check(row.at("stage")!="Lease" && row.at("stage")!="Status",
                "replaced poll stops silently instead of observing the new binding");
        }
        if(!diagnostics)check(diagnosticSinkCalls==0,"disabled diagnostics remain silent during status reentrancy");
        if(sample.rebind) {
            check(f.endpoint->lease && f.endpoint->lease->active && !f.endpoint->lease->attempted &&
                !f.endpoint->lease->completed && f.endpoint->lease->outcome==E_PENDING && !f.endpoint->closeAfterWrite &&
                f.boundGeneration>generation && f.endpoint->memoryResponse==reboundReceipt,
                "old bind/status/edit/poll result cannot reject, complete, or overwrite the new binding");
            f.endpoint->lease->diagnostic.sink=captureDiagnostic;
            f.backspace();check(f.context.drain()==S_OK,"explicit input after status-query rebind");
            f.endpoint->tick();f.expect("applied",true,2);
            check(f.m.writes==priorWrites+1 && f.context.requestCalls==priorWrites+1,
                "fresh explicit input is the sole new edit after status-query rebind");
        } else check(!f.endpoint->lease && f.endpoint->memoryResponse.is_null(),
            "cleared validation cannot emit an old reply even when GetStatus returned S_OK");
    }
}
void bindingQueryOutputsCannotTargetReentrantBinding() {
    for(const bool diagnostics:{false,true})for(const bool focusQuery:{true,false}) {
        resetDiagnostics();DispatcherFixture f;f.m.text=L"keep";f.m.first=f.m.last=4;
        std::weak_ptr<Lease> original;bool reentered=false,retained=false;json reboundReceipt;
        auto rebind=[&] {
            if(reentered)return;reentered=true;original=f.endpoint->lease;
            f.endpoint->lease->diagnostic.enabled=diagnostics;f.endpoint->lease->diagnostic.sink=captureDiagnostic;
            f.endpoint->listen();f.sequence=0;f.bind();reboundReceipt=f.endpoint->memoryResponse;
            {const auto old=original.lock();retained=old && !old->active;}
            if(focusQuery)f.manager.focusResult=E_ACCESSDENIED;else f.manager.document.topResult=E_ACCESSDENIED;
        };
        if(focusQuery)f.manager.beforeFocusReturn=rebind;else f.manager.document.beforeTopReturn=rebind;
        f.send("bind32r2",{{"window",uint64_t(1)},{"focus",uint64_t(2)}});
        f.manager.beforeFocusReturn={};f.manager.document.beforeTopReturn={};
        f.manager.focusResult=f.manager.document.topResult=S_OK;
        check(reentered && retained && original.expired() && f.endpoint->lease && f.endpoint->lease->active &&
            f.endpoint->lease->document.Get()==&f.manager.document && f.endpoint->lease->context.Get()==&f.context &&
            f.endpoint->memoryResponse==reboundReceipt && !f.endpoint->closeAfterWrite &&
            f.context.requestCalls==0 && f.m.writeCalls==0,
            "failed original GetFocus/GetTop outputs cannot clear or reject the reentrant binding");
        f.backspace();check(f.context.drain()==S_OK,"fresh edit after reentrant binding query");
        f.endpoint->tick();f.expect("applied",true,2);
        check(f.context.requestCalls==1 && f.m.writes==1,"new binding remains independently editable");
    }
}
void dispatcherDeleteFailuresStayUnknown() {
    for(unsigned mode=0;mode<3;++mode) {
        DispatcherFixture f;f.m.text=L"A\x4e2d" L"B";f.m.first=1;f.m.last=2;f.bind();
        if(mode==0)f.m.write=E_ACCESSDENIED;
        if(mode==1){f.m.failCollapseCall=1;f.m.collapse=TF_E_NOLOCK;}
        if(mode==2)f.context.setSelectionResult=TF_E_DISCONNECTED;
        f.backspace();
        const HRESULT expected=mode==0?E_ACCESSDENIED:mode==1?TF_E_NOLOCK:TF_E_DISCONNECTED;
        check(f.context.drain()==expected && f.endpoint->lease->completed && f.endpoint->lease->attempted,
            "delete preserves the failing stage result");
        check(f.m.writeCalls==1 && f.m.writes==(mode==0?0U:1U) && f.m.selections==0 &&
            f.context.setSelectionCalls==(mode==2?1U:0U),"later edit stages cannot conceal write or selection failure");
        check(f.m.text==(mode==0?L"A\x4e2d" L"B":L"AB"),
            "failed SetText preserves text; post-write failure does not roll back committed deletion");
        f.endpoint->tick();f.expect("unknown",false,2);
        check(f.endpoint->closeAfterWrite,"an attempted failed edit remains unknown even when the fake rejected its write");
        const auto receipt=f.endpoint->memoryResponse;
        f.endpoint->tick();f.endpoint->tick();
        check(f.m.writeCalls==1 && f.endpoint->memoryResponse==receipt,"waiting after unknown cannot replay deletion");
        // Simulate the dispatcher's transport-close path, then try the old bound
        // identity. Only a fresh bind may authorize a new user action.
        const auto staleGeneration=f.boundGeneration;
        f.endpoint->listen();f.sequence=0;f.backspace();f.expect("unsupported",false,1);
        check(f.endpoint->closeAfterWrite && !f.context.pending && f.m.writeCalls==1,
            "first frame must bind before any edit");
        f.endpoint->listen();f.sequence=0;f.bind();
        check(f.boundGeneration!=staleGeneration,"reconnect advances generation");
        f.boundGeneration=staleGeneration;
        f.backspace();f.expect("failed",false,2,"stale-generation");
        check(!f.context.pending && f.m.writeCalls==1,"old identity cannot replay an uncertain deletion after reconnect");
    }
}
void dispatcherDeleteReadbackAndRecovery() {
    // These are synthetic host behaviors, not a reproduction of Electron.
    // Reject a lost range before writing. Only independent host readback
    // can detect an accepted but unapplied nonempty deletion.
    enum class Host { Apply, EmptyRange, DiscardDelete };
    for(const auto behavior:{Host::Apply,Host::EmptyRange,Host::DiscardDelete}) {
        for(const bool selected:{false,true}) {
            DispatcherFixture f;
            f.context.synchronousEdit=true;
            f.m.text=L"\x6d4b\x8bd5"; // two committed Chinese BMP characters
            f.m.first=selected?1:2;f.m.last=2;
            f.m.ignoreRangeExtension=behavior==Host::EmptyRange;
            f.m.discardDeletion=behavior==Host::DiscardDelete;
            f.bind();
            const auto generation=f.boundGeneration;
            f.backspace();f.endpoint->tick();
            if (!selected && behavior==Host::EmptyRange) {
                f.expect("unknown",false,2);
                f.endpoint->tick();
                check(f.endpoint->closeAfterWrite && f.m.startShifts.back().moved==-1 &&
                    f.m.text==L"\x6d4b\x8bd5" && f.m.writeCalls==0 && f.m.selections==0,
                    "lost range after movement cannot acknowledge or repeat an empty write");
                continue;
            }
            f.expect("applied",true,2);
            const bool applied=behavior!=Host::DiscardDelete;
            check(f.m.writeRanges.size()==1 &&
                f.m.writeRanges[0].first==1 &&
                f.m.writeRanges[0].last==2 && f.m.writeRanges[0].replacementUnits==0,
                "capture the final range independently of edge movement");
            if(!selected) {
                check(f.m.startShifts.size()==2 && f.m.startShifts.back().moved==-1,
                    "edge moves before nonempty deletion");
            } else {
                check(f.m.startShifts.empty(),"a selection bypasses range construction");
            }
            check(f.m.text==(applied?L"\x6d4b":L"\x6d4b\x8bd5"),
                "successful edit reply alone is not independent host readback");
            f.endpoint->tick();
            check(f.m.writeRanges.size()==1,"successful callback is not replayed");
            f.edit();f.endpoint->tick();f.expect("applied",true,3);
            check(f.endpoint->identity.generation==generation && f.m.writeRanges.size()==2 &&
                f.m.text==(applied?L"\x6d4b" L"new":L"\x6d4b" L"new" L"\x8bd5"),
                "new user input after a deletion is written once");
        }
    }
    DispatcherFixture sequence;
    sequence.context.synchronousEdit=true;
    sequence.m.text=L"\x6d4b\x8bd5";
    sequence.m.first=sequence.m.last=2;
    sequence.bind();
    for(uint64_t id=2;id<=5;++id) {
        sequence.backspace();sequence.endpoint->tick();
        sequence.expect(id<=3?"applied":"delete-boundary",true,id);
        check(sequence.m.text.size()==(id==2?1U:0U),"repeated deletion stops at document start");
    }
    check(sequence.m.writeRanges.size()==2 && sequence.m.selections==2,
        "boundary no-ops do not issue empty mutations");
    sequence.edit();sequence.endpoint->tick();sequence.expect("applied",true,6);
    check(sequence.m.text==L"new" && sequence.m.writeRanges.size()==3,"typing works after repeated boundary no-ops");
}

void navigationDiagnostics() {
    for (const bool sync : {false,true}) {
        DispatcherFixture f;f.context.synchronousEdit=sync;f.bind();
        uint64_t id=1;
        for (const auto key : {"ArrowLeft","ArrowRight","LineStart","LineEnd","LineUp","LineDown","PageUp","PageDown"}) {
            f.send("edit",{{"text",""},{"key",key},{"extend",false}});
            if(!sync) check(f.endpoint->memoryResponse.is_null() && f.context.drain()==S_OK,"wait for navigation callback");
            f.endpoint->tick();f.expect("navigation-limit",true,++id);
            check(!f.m.writes && !f.context.setSelectionCalls && !f.endpoint->closeAfterWrite,"empty TSF store does not move or disconnect");
        }
        f.edit();
        if(!sync) check(f.context.drain()==S_OK,"input after stationary navigation");
        f.endpoint->tick();f.expect("applied",true,++id);
        check(f.m.text==L"new" && f.m.writes==1 && f.m.selections==1,"no stale limit or automatic retry");
    }
    Fixture selected;selected.m.text=L"ab";selected.m.first=0;selected.m.last=2;
    selected.apply({},"ArrowRight",true);
    check(selected.lease->noOp==Lease::NoOp::NavigationLimit && !selected.m.selections &&
        selected.m.first==0 && selected.m.last==2,"blocked extension preserves selection");
    selected.apply({},"LineEnd");
    check(selected.lease->noOp==Lease::NoOp::None && selected.m.selections==1 &&
        selected.m.first==2 && selected.m.last==2,"stationary active end still collapses selection");
    auto verify=[](const char* key,LONG from,LONG to,const char* stage,bool wrapped=false) {
        resetDiagnostics();DispatcherFixture f;WrappedView view(f.m);
        if(wrapped)f.context.testView=&view;
        f.m.text=wrapped?std::wstring(120,L'x'):std::wstring(L"ab\rcd\ref");
        f.m.first=f.m.last=from;f.bind();
        f.endpoint->lease->diagnostic.enabled=true;f.endpoint->lease->diagnostic.sink=captureDiagnostic;
        f.send("edit",{{"text",""},{"key",key},{"extend",false}});
        check(f.context.drain()==S_OK,"navigation callback");f.endpoint->tick();
        f.expect(from==to?"navigation-limit":"applied",true,2);
        check(diagnosticAt(stage).at("action")==key && diagnosticAt(stage).at("actual")==((to>from)-(to<from)) &&
            (from==to || diagnosticAt("SetSelection").at("hr")==0) && f.m.first==to && f.m.last==to &&
            !f.m.writes && f.context.selectionCalls==1 && f.context.setSelectionCalls==(from==to?0U:1U),
            "record the navigation verb and direction without another selection query");
    };
    verify("ArrowLeft",4,3,"StepShift");verify("ArrowRight",4,5,"StepShift");
    verify("LineStart",4,3,"RowShift");verify("LineEnd",4,5,"RowShift");
    verify("LineUp",4,1,"RowShift");verify("LineDown",4,7,"RowShift");
    verify("PageUp",4,0,"RowShift");verify("PageDown",4,8,"RowShift");
    verify("LineDown",4,14,"RowHit",true);verify("LineStart",3,3,"RowBoundary");
    verify("LineStart",10,10,"RowHit",true);
}

void dispatcherDiagnosticsPreserveV2() {
    resetDiagnostics();DispatcherFixture f;f.m.text=L"AB";f.m.first=f.m.last=2;f.bind();
    f.endpoint->lease->diagnostic.enabled=true;f.endpoint->lease->diagnostic.sink=captureDiagnostic;
    f.backspace();
    check(f.endpoint->memoryResponse.is_null() && f.context.pending,"diagnostic enqueue remains unacknowledged");
    const auto& request=diagnosticAt("RequestEditSession");
    check(request.at("hrKnown")==true && request.at("hr")==0,
        "RequestEditSession outer success is recorded independently of callback success");
    check(f.context.drain()==S_OK,"diagnosed dispatcher callback");
    f.endpoint->tick();f.expect("applied",true,2);
    check(f.endpoint->memoryResponse.size()==7 && f.m.text==L"A" && f.m.writes==1 &&
        diagnosticAt("Reply").at("stage")=="Reply","diagnostic reply observation does not add any v2 fields");
}
void requestDiagnosticsDistinguishSessionResultAvailability() {
    struct Case { HRESULT request,session;bool writesSession; };
    const Case cases[]={
        {S_OK,TF_S_ASYNC,true},{S_OK,TF_E_NOLOCK,true},
        {E_ACCESSDENIED,S_OK,true},{E_ACCESSDENIED,TF_S_ASYNC,true},
        {E_ACCESSDENIED,TF_S_ASYNC,false},{S_FALSE,S_OK,true}
    };
    for(const auto& sample:cases) {
        resetDiagnostics();DispatcherFixture f;f.m.text=L"keep";f.bind();
        f.endpoint->lease->diagnostic.enabled=true;f.endpoint->lease->diagnostic.sink=captureDiagnostic;
        f.context.requestResult=sample.request;f.context.sessionResult=sample.session;
        f.context.writesSessionResult=sample.writesSession;f.backspace();
        const auto& row=diagnosticAt("RequestEditSession");
        const bool sessionKnown=sample.request==S_OK;
        check(row.at("hrKnown")==true && row.at("hr")==static_cast<uint32_t>(sample.request) &&
            row.at("actual")==static_cast<int>(sessionKnown) &&
            row.at("requested")==static_cast<uint32_t>(sessionKnown?sample.session:0),
            "session HRESULT bits are known only when RequestEditSession returns exactly S_OK");
        check(f.context.requestCalls==1 && f.m.writeCalls==0 && f.m.text==L"keep",
            "diagnosing request result availability cannot execute or repeat a pending edit");
        if(f.context.pending) {
            f.endpoint->invalidate();check(f.context.drain()==E_ABORT,"retire pending diagnostic fixture without writing");
        }
    }
}
void pendingDiagnosticPollsStayQuietUntilRejection() {
    resetDiagnostics();DispatcherFixture f;f.m.text=L"keep";f.bind();
    f.endpoint->lease->diagnostic.enabled=true;f.endpoint->lease->diagnostic.sink=captureDiagnostic;
    f.backspace();
    const auto eventsBefore=diagnosticEvents.size();const auto callsBefore=diagnosticSinkCalls;
    for(unsigned poll=0;poll<4;++poll)f.endpoint->tick();
    check(diagnosticEvents.size()==eventsBefore && diagnosticSinkCalls==callsBefore &&
        f.context.pending && !f.endpoint->lease->completed && f.endpoint->memoryResponse.is_null(),
        "successful pending polls do not consume edit diagnostic events or claim completion");
    f.context.status=TS_SD_READONLY;f.endpoint->tick();
    check(diagnosticEvents.size()==eventsBefore+1 && diagnosticSinkCalls==callsBefore+1,
        "existing poll emits only one rejection observation");
    const auto& rejection=diagnosticEvents.back();
    check(rejection.at("stage")=="Lease" && rejection.at("value")==0 && rejection.at("value2")==17 &&
        rejection.at("hrKnown")==false && rejection.at("sequence")==2,
        "read-only poll rejection uses the fixed reason without inventing an API HRESULT");
    check(f.context.requestCalls==1 && f.m.writeCalls==0 && f.context.pending && !f.endpoint->lease->active,
        "read-only polling revokes the existing edit without requesting or writing again");
    check(f.context.drain()==E_ABORT && !f.endpoint->lease->attempted && f.m.text==L"keep" && f.m.writeCalls==0,
        "delayed callback still refuses the lease revoked by read-only status");
    f.endpoint->tick();f.expect("edit-not-sent",false,2);
    check(f.context.requestCalls==1 && f.m.writeCalls==0 && f.endpoint->closeAfterWrite,
        "read-only rejection and diagnostics never replay the pending edit");
}
void rejectedEditDoesNotInheritPreviousDiagnosticResult() {
    for(const bool staleGeneration:{true,false}) {
        resetDiagnostics();DispatcherFixture f;f.m.text=L"AB";f.m.first=f.m.last=2;f.bind();
        f.endpoint->lease->diagnostic.enabled=true;f.endpoint->lease->diagnostic.sink=captureDiagnostic;
        f.backspace();check(f.context.drain()==S_OK,"seed a completed successful edit");
        f.endpoint->tick();f.expect("applied",true,2);
        check(diagnosticAt("Reply").at("hrKnown")==true && diagnosticAt("Reply").at("hr")==0,
            "the first successful edit has a known HRESULT");

        resetDiagnostics();
        if(staleGeneration)++f.boundGeneration;
        else {
            changingIdentity=fakeForeground();changingIdentity.focus=reinterpret_cast<HWND>(3);
            f.endpoint->lease->foreground=changedForeground;
        }
        f.backspace();f.expect("failed",false,3,staleGeneration?"stale-generation":"focus-changed");
        check(f.context.requestCalls==1 && !f.context.pending && f.m.text==L"A" && f.m.writeCalls==1 &&
            f.endpoint->lease->completed && f.endpoint->lease->outcome==S_OK,
            "pre-request rejection preserves prior business state without issuing another edit");
        const auto& reply=diagnosticAt("Reply");
        check(reply.at("sequence")==3 && reply.at("hrKnown")==false &&
            reply.at("hr")==static_cast<uint32_t>(E_PENDING),
            "new rejected sequence cannot inherit the previous edit's successful HRESULT");
        for(const auto& row:diagnosticEvents)
            check(row.at("stage")!="RequestEditSession" && row.at("stage")!="Callback" && row.at("stage")!="Complete",
                "pre-request rejection must not invent a callback or completion record");
        f.endpoint->closePipe();
        check(diagnosticAt("Disconnect").at("sequence")==3 && diagnosticAt("Disconnect").at("hrKnown")==false,
            "disconnect of the rejected sequence also has no inherited completion result");
    }
}
class DiagnosticEnvironmentRestore {
public:
    DiagnosticEnvironmentRestore() {
        SetLastError(ERROR_SUCCESS);
        const DWORD needed=GetEnvironmentVariableW(yime::touchdiag::kEnvironment,nullptr,0);
        if(needed) {
            std::vector<wchar_t> buffer(needed);
            const DWORD copied=GetEnvironmentVariableW(yime::touchdiag::kEnvironment,buffer.data(),needed);
            check(copied<needed,"capture original process diagnostic environment");
            value_.assign(buffer.data(),copied);present_=true;
        } else {
            const DWORD result=GetLastError();
            check(result==ERROR_SUCCESS || result==ERROR_ENVVAR_NOT_FOUND,"read original process diagnostic environment");
            present_=result!=ERROR_ENVVAR_NOT_FOUND;
        }
    }
    ~DiagnosticEnvironmentRestore() noexcept { if(!restored_)restore(); }
    bool restore() noexcept {
        restored_=SetEnvironmentVariableW(yime::touchdiag::kEnvironment,present_?value_.c_str():nullptr)!=FALSE;
        return restored_;
    }
private:
    bool present_=false,restored_=false;
    std::wstring value_;
};
void diagnosticEnvironmentRequiresExactOptIn() {
    DiagnosticEnvironmentRestore restore;
    for(const wchar_t* value:{L"",L"0",L"true",L"11",L"1"}) {
        check(SetEnvironmentVariableW(yime::touchdiag::kEnvironment,value)!=FALSE,"set isolated process diagnostic option");
        SetLastError(ERROR_INVALID_HANDLE);
        check(yime::touchdiag::EnabledFromEnvironment()==(std::wstring(value)==L"1") &&
            GetLastError()==ERROR_INVALID_HANDLE,"only exact environment value 1 enables diagnostics and preserves last error");
    }
    // Even with the process opt-in present, the memory-only constructor must
    // remain offline/default-off. It does not activate the production endpoint.
    resetDiagnostics();DispatcherFixture f;f.bind();f.endpoint->lease->diagnostic.sink=captureDiagnostic;
    check(!f.endpoint->diagnosticEnabled && !f.endpoint->lease->diagnostic.enabled,
        "memory fixture does not inherit production environment opt-in");
    f.edit();check(f.context.drain()==S_OK,"memory edit under process opt-in");f.endpoint->tick();f.expect("applied",true,2);
    check(diagnosticSinkCalls==0,"environment alone cannot turn on the memory fixture sink");
    check(restore.restore(),"restore original process diagnostic environment");
}
void diagnosticBudgetIsSharedAndFailureSafe() {
    using namespace yime::touchdiag;
    resetDiagnostics();auto budget=std::make_shared<Budget>();Recorder first(budget,1);
    first.enabled=true;first.sink=captureDiagnostic;Recorder second=first;
    first.emit({Stage::Callback});
    const auto used=budget->usedBytes.load();
    check(used>0 && used<kMaxBytes && diagnosticSinkCalls==1,"diagnostic sink reserves a bounded record");
    budget->usedBytes=kMaxBytes;
    first.emit({Stage::Complete,S_OK,true});second.emit({Stage::Reply});
    check(diagnosticSinkCalls==1 && budget->usedBytes==kMaxBytes,
        "copied request recorders share the endpoint budget and stop at its limit");

    resetDiagnostics();auto failingBudget=std::make_shared<Budget>();Recorder throwing(failingBudget,2);
    throwing.enabled=true;throwing.sink=throwingDiagnostic;throwing.emit({Stage::Callback});
    check(diagnosticSinkCalls==1 && failingBudget->usedBytes>0,
        "sink failure consumes budget and is never retried");
}
void actualDispatcherV2Contract() {
    DispatcherFixture f;f.m.text=L"keep";f.bind();
    const auto generation=f.boundGeneration;
    f.send("status");f.expect("ready",true,2);
    check(f.endpoint->identity.generation==generation && f.endpoint->lease->active && !f.context.pending &&
        f.m.text==L"keep" && f.m.writes==0 && f.m.selections==0,"actual status has no mutation");
    f.edit();check(f.endpoint->memoryResponse.is_null() && f.context.pending && f.m.writes==0,
        "dispatcher cannot acknowledge asynchronous enqueue");
    check(f.context.drain()==S_OK,"memory async edit");f.endpoint->tick();f.expect("applied",true,3);
    check(f.m.writes==1 && f.endpoint->memoryResponse.at("generation")==generation,"applied identity");
    f.send("close");f.expect("closed",true,4);
    check(f.endpoint->memoryResponse.at("generation")==generation && !f.endpoint->lease->active &&
        f.endpoint->identity.generation>generation,"close receipt echoes old identity then revokes");
    f.send("status");f.expect("unavailable",true,5,"stale-generation");
    check(!f.endpoint->lease->active && f.m.writes==1,"status after close cannot revive session");
}
void dispatcherStaleIdentityAndNoRevival() {
    DispatcherFixture f;f.bind();f.endpoint->invalidate();
    f.send("status");f.expect("unavailable",true,2,"stale-generation");
    check(f.endpoint->memoryResponse.at("generation")==f.endpoint->identity.generation,"status reports current generation");
    f.edit();f.expect("failed",false,3,"stale-generation");
    check(!f.context.pending && f.m.writes==0,"stale edit never requests write lock");
    f.endpoint->listen();f.sequence=0;f.bind();
    f.activation="former-activation";f.edit();f.expect("failed",false,2,"stale-activation");
    check(!f.context.pending && f.m.writes==0,"wrong activation cannot write");

    DispatcherFixture delayed;delayed.m.text=L"keep";delayed.bind();delayed.edit();
    auto old=delayed.endpoint->lease;const auto oldGeneration=delayed.boundGeneration;
    delayed.endpoint->listen();delayed.sequence=0;delayed.bind();
    check(delayed.boundGeneration>oldGeneration && !old->active,"reconnect creates new lease");
    const auto boundReceipt=delayed.endpoint->memoryResponse;
    check(delayed.context.drain()==E_ABORT && delayed.m.writes==0 && delayed.m.text==L"keep",
        "old asynchronous callback cannot write after real dispatcher rebind");
    check(delayed.endpoint->memoryResponse==boundReceipt,"old callback cannot replace new bind receipt");
    delayed.edit();check(delayed.context.drain()==S_OK,"new edit allowed");delayed.endpoint->tick();
    delayed.expect("applied",true,2);check(delayed.m.writes==1,"only new input writes once");
}
void dispatcherUnknownAndEligibility() {
    DispatcherFixture f;f.bind();f.m.afterWrite=[&]{f.endpoint->invalidate();};f.edit();
    check(f.context.drain()==E_ABORT,"reentrant mutation outcome");f.endpoint->tick();f.expect("unknown",false,2);
    check(f.m.writes==1 && f.endpoint->memoryResponse.at("generation").get<uint64_t>()>f.boundGeneration &&
        f.endpoint->closeAfterWrite,"partial edit outcome stays unknown and stops session");
    DispatcherFixture disabled;disabled.eligibility->query=inactiveProfile;
    disabled.send("bind32r2",{{"window",uint64_t(1)},{"focus",uint64_t(2)}});
    disabled.expect("bind-rejected",false,1,"profile-inactive");
    check(!disabled.context.pending && disabled.m.writes==0 && !disabled.endpoint->lease->active,
        "inactive dedicated profile cannot bind");
    DispatcherFixture statusUnknown;statusUnknown.context.statusResult=S_FALSE;
    statusUnknown.send("bind32r2",{{"window",uint64_t(1)},{"focus",uint64_t(2)}});
    statusUnknown.expect("bind-rejected",false,1,"context-status-unavailable");
    check(!statusUnknown.context.pending && statusUnknown.m.writes==0,"unknown writable status fails closed");
}
// The host-key channel with its four Windows calls replaced. No key is sent and
// no application takes one, so this is no evidence about any real host.
struct KeyWorld {
    std::vector<INPUT> chord;
    WORD active = 0;
    UINT count = 4;
    bool targetHeld = false;
    UINT inserted=2;std::vector<std::pair<WORD,bool>> sends;
    ULONG_PTR tag=0,extra=0;bool modifier=false;LONGLONG now=1000;
};
KeyWorld keyWorld;
UINT WINAPI fakeInsert(UINT n, LPINPUT events, int size) {
    check(size==sizeof(INPUT),"valid input size");
    for (UINT i=0; i<n; ++i) keyWorld.chord.push_back(events[i]);
    keyWorld.tag=events[0].ki.dwExtraInfo;
    return n==4 ? keyWorld.count : n;
}
UINT fakeKeySend(WORD vk,ULONG_PTR tag,bool releaseOnly) noexcept {
    keyWorld.sends.push_back({vk,releaseOnly});keyWorld.tag=tag;return releaseOnly?1:keyWorld.inserted;
}
ULONG_PTR fakeKeyExtra() noexcept { return keyWorld.extra; }
bool fakeKeyModifier() noexcept { return keyWorld.modifier; }
LONGLONG fakeKeyNow() noexcept { return keyWorld.now; }
struct KeyFixture : DispatcherFixture {
    KeyFixture() {
        keyWorld=KeyWorld{};
        endpoint->keys.insert=fakeInsert;
        endpoint->keys.matches=[](WORD vk) noexcept {return keyWorld.active==vk;};
        endpoint->keys.targetDown=[](WORD) noexcept {return keyWorld.targetHeld;};
        endpoint->keys.send=fakeKeySend;endpoint->keys.extra=fakeKeyExtra;
        endpoint->keys.modifierHeld=fakeKeyModifier;endpoint->keys.now=fakeKeyNow;
        endpoint->keys.frequency=1000; // One tick of the fake clock is one millisecond.
        m.text=L"keep";bind();
    }
    void key(const char* name="ArrowLeft"){send("key",{{"key",name}});}
    // The application thread takes the registered key after waiting this long.
    bool take(WORD vk,bool down,LONGLONG waited=0,bool canVeto=true) {
        keyWorld.extra=keyWorld.tag;keyWorld.now+=waited;
        const bool eaten=endpoint->hostKeyEvent(vk,down,canVeto,canVeto ? &context : nullptr);
        keyWorld.extra=0;return eaten;
    }
    bool untouched() const {
        return m.text==L"keep" && m.writeCalls==0 && m.selections==0 && context.requestCalls==0 && !context.pending;
    }
};
// The host accepts all four messages, posts the actual command to its own
// queue, then returns. A reconnect in that gap must not enable confirmation.
void delayedApplicationCommandIsNotTerminal() {
    const std::string id="0123456789abcdef0123456789abcdef";
    KeyFixture f;
    f.send("key",{{"key","CtrlV"},{"recoveryId",id}});
    check(keyWorld.chord.size()==4,"complete chord inserted");
    bool queued=false;
    unsigned returned=0;
    auto windowProc=[&](WORD vk,bool down) {
        if (vk=='V' && down) queued=true;
        ++returned;
    };
    for (const auto& e:keyWorld.chord) {
        const bool down=(e.ki.dwFlags & KEYEVENTF_KEYUP)==0;
        if(e.ki.wVk==VK_CONTROL) keyWorld.active=down ? VK_CONTROL : 0;
        check(!f.take(e.ki.wVk,down),"message not vetoed");
        windowProc(e.ki.wVk,down);
    }
    f.endpoint->tick(); f.expect("delivered",true,2);
    // Simulate the client losing the reply, closing and binding again.
    f.endpoint->closePipe(); f.sequence=0; f.bind();
    check(returned==4 && queued && f.m.text==L"keep","command still pending after all returns");
    f.send("terminal"); f.expect("unverified",false,2);
    if(queued) {f.m.text+=L"late";queued=false;}
    check(f.m.text==L"keeplate","application changed after message return");
    f.send("terminal"); f.expect("unverified",false,3);
    check(keyWorld.chord.size()==4,"no replay");
    for (UINT n=0;n<4;++n) {
        KeyFixture other; keyWorld.count=n;
        other.send("key",{{"key","CtrlV"},{"recoveryId",id}});
        other.endpoint->closePipe(); other.sequence=0; other.bind();
        other.send("terminal");
        if (n==0) other.expect(("final-v2-"+id).c_str(),true,2);
        else other.expect("unverified",false,2);
    }
}
struct ProtectedFixture : DispatcherFixture {
    ProtectedFixture() {endpoint->legacyFixture=false; context.testView=&manager.document.view; bind();}
    void reconnect() {endpoint->closePipe(); sequence=0; bind();}
    std::string reserve() {
        send("reserve32r2");
        auto outcome=endpoint->memoryResponse.at("outcome").get<std::string>();
        check(outcome.size()==45 && outcome.substr(0,13)=="reserved32r2-","one native ticket");
        return outcome.substr(13);
    }
    void rangeEdit(const char* key,bool extend=false,const char* result="done32r2-") {
        const auto id=reserve();
        send("edit32r2",{{"text",""},{"key",key},{"extend",extend},{"recoveryId",id}});
        endpoint->tick();
        if (!result) {
            expect("unknown",false,sequence);
            reconnect(); proof("unknown",false); settle(id,false); return;
        }
        expect((std::string(result)+id).c_str(),true,sequence);
        settle(id);
    }
    void submit(const std::string& id) {
        send("edit32r2",{{"text","new"},{"key",""},{"extend",false},{"recoveryId",id}});
    }
    void proof(const std::string& result,bool ok=true){
        send("proof32r2"); expect(result.c_str(),ok,sequence);
    }
    void settle(const std::string& id,bool ok=true) {
        send("settle32r2",{{"recoveryId",id}});
        expect(ok?("settled32r2-"+id).c_str():"unverified",ok,sequence);
    }
};
void protectedDelivery32() {
    Document other;
    ProtectedFixture f;
    f.context.synchronousEdit=true;
    const auto id=f.reserve();
    f.submit(id); f.endpoint->tick();
    f.expect(("done32r2-"+id).c_str(),true,3);
    // Simulate lost immediate reply and a new pipe. HWND is unchanged.
    f.endpoint->closePipe(); f.sequence=0; f.manager.alternate=&other; f.bind();
    f.proof("unverified",false); f.settle(id,false);
    f.manager.alternate=nullptr; f.reconnect(); f.proof("done32r2-"+id);
    f.submit(id); f.expect("unverified",false,f.sequence);
    f.send("reserve32r2"); f.expect("occupied",false,f.sequence);
    f.settle(std::string(32,'0'),false); f.proof("done32r2-"+id);
    f.settle(id); f.proof("unverified",false);
    f.reconnect(); f.settle(id); // successful write, release ACK lost
    f.manager.alternate=&other; f.reconnect(); f.settle(id,false);
    f.manager.alternate=nullptr; f.reconnect(); f.settle(id);
    f.submit(id); f.expect("unverified",false,f.sequence);
    check(f.m.text==L"new" && f.m.writeCalls==1 && !other.context.m.writeCalls,"no duplicate after ack");
    ProtectedFixture restarted; restarted.proof("unverified",false);
    restarted.submit(id); restarted.expect("unverified",false,restarted.sequence);
    check(!restarted.m.writeCalls,"no adoption by another endpoint");
    ProtectedFixture unused;
    const auto abandoned=unused.reserve();
    unused.reconnect(); unused.proof("none32r2-"+abandoned);
    unused.submit(abandoned); unused.expect("unverified",false,unused.sequence);
    check(unused.m.writeCalls==0,"crash before transmission");
    unused.settle(abandoned); unused.reconnect(); unused.settle(abandoned);
    unused.settle(id,false); restarted.settle(abandoned,false);
    unused.manager.alternate=&other; unused.reconnect(); unused.settle(abandoned,false);
    unused.manager.alternate=nullptr; unused.reconnect(); unused.settle(abandoned);
    unused.proof("unverified",false);
    ProtectedFixture rejected;
    rejected.context.requestResult=E_ACCESSDENIED; rejected.context.retainUnexpectedCallback=true;
    const auto no=rejected.reserve(); rejected.submit(no); rejected.endpoint->tick();
    rejected.expect(("none32r2-"+no).c_str(),true,rejected.sequence);
    rejected.reconnect(); rejected.proof("none32r2-"+no); rejected.settle(no);
    check(rejected.context.drain()==E_ABORT && !rejected.m.writeCalls,"late write after refusal");
    ProtectedFixture async;
    const auto pending=async.reserve(); async.submit(pending);
    check(async.endpoint->receipt->result()=="busy32r2-"+pending && !async.m.writes,"async in transit");
    async.reconnect(); async.proof("none32r2-"+pending);
    check(async.context.drain()==E_ABORT && async.m.writeCalls==0,"revoked before pickup");
    ProtectedFixture partial;
    partial.context.synchronousEdit=true; partial.context.setSelectionResult=E_FAIL;
    const auto uncertain=partial.reserve(); partial.submit(uncertain); partial.endpoint->tick();
    partial.expect(("closed32r2-"+uncertain).c_str(),true,partial.sequence);
    check(partial.endpoint->receipt->callbackResult==E_FAIL && partial.context.setSelectionCalls==1 &&
          !partial.m.selections,"post-insert failure retained");
    partial.reconnect(); partial.proof("closed32r2-"+uncertain);
    partial.settle(id,false);
    partial.submit(uncertain); partial.expect("unverified",false,partial.sequence);
    partial.proof("closed32r2-"+uncertain); partial.settle(uncertain);
    check(partial.m.writeCalls==1 && partial.m.text==L"new","partial write not repeated");
    KeyFixture keys; keys.endpoint->legacyFixture=false; keys.context.testView=&keys.manager.document.view;
    keys.send("reserve32r2");
    const auto keyID=keys.endpoint->memoryResponse.at("outcome").get<std::string>().substr(13);
    keys.send("key32r2",{{"key","CtrlV"},{"recoveryId",keyID}});
    keys.expect(("none32r2-"+keyID).c_str(),true,3);
    keys.send("proof32r2"); keys.expect(("none32r2-"+keyID).c_str(),true,4);
    keys.key(); keys.expect("unsupported",false,5);
    check(keys.untouched() && keyWorld.sends.empty() && keyWorld.chord.empty(),"no app handoff");
}

void reviewIdentity32r2() {
    DispatcherFixture legacy;
    legacy.endpoint->legacyFixture=false;
    legacy.send("bind",{{"window",uint64_t(1)},{"focus",uint64_t(2)}});
    legacy.expect("unsupported",false,1);
    check(!legacy.endpoint->lease && !legacy.context.requestCalls,"old bind refused before reservation");
    check(editCapability("","future",false)==EditCapability::Unsupported &&
          editCapability("","CopyText",false)==EditCapability::ClipboardWrite &&
          editCapability("","PasteText",false)==EditCapability::DirectRange &&
          editCapability("","CtrlV",false)==EditCapability::Unsupported &&
          editCapability("abc","",false)==EditCapability::DirectRange,"positive capability list");
    for (int mode=0; mode<6; ++mode) {
        Document other;
        ProtectedFixture f;
        f.context.synchronousEdit=true;
        f.context.normalizeActive=true;
        f.m.text=L"ab"; f.m.first=f.m.last=2;
        if (mode==0) f.context.testView=nullptr;
        const auto id=f.reserve();
        f.send("edit32r2",{{"text",""},{"key","ArrowLeft"},{"extend",true},{"recoveryId",id}});
        f.endpoint->tick();
        f.expect(("closed32r2-"+id).c_str(),true,f.sequence);
        f.reconnect();
        if (mode!=0) f.proof("closed32r2-"+id);
        if (mode==1) f.context.testView=&other.view;
        if (mode==2) f.context.owner=&other;
        if (mode==3) f.context.staticStatus=TS_SS_TRANSITORY;
        if (mode==4) f.endpoint->retireDocument(nullptr,&f.context);
        if (mode==5) f.endpoint->retireDocument(&f.manager.document,nullptr);
        f.reconnect(); f.proof("unverified",false);
        if (mode==1) {
            f.context.testView=&f.manager.document.view;
            f.reconnect(); f.proof("unverified",false);
        }
        check(f.m.text==L"ab" && f.m.first==1 && f.m.last==2 && !f.m.writeCalls &&
              f.m.selections==1 && f.context.requestCalls==1 && f.endpoint->receipt &&
              f.endpoint->receipt->id==id,"ambiguous review never adopts, releases or edits");
    }
    ProtectedFixture stale;
    const auto id=stale.reserve();
    stale.context.testView=nullptr;
    stale.submit(id); stale.expect(("none32r2-"+id).c_str(),true,stale.sequence);
    check(!stale.context.requestCalls && !stale.m.writeCalls && !stale.m.selections,"lost view before edit");
}

void queuedViewChange32r2() {
    enum class Change { Queued, BeforeInsert, BeforeSelection, AfterInsert, NoView };
    for (auto when : {Change::Queued, Change::BeforeInsert, Change::BeforeSelection,
                      Change::AfterInsert, Change::NoView}) {
        ProtectedFixture f;
        WrappedView other(f.m);
        f.m.text=L"ab"; f.m.first=f.m.last=2;
        if (when==Change::NoView) f.context.testView=nullptr;
        const auto id=f.reserve();
        if (when==Change::BeforeSelection)
            f.send("edit32r2",{{"text",""},{"key","ArrowLeft"},{"extend",true},{"recoveryId",id}});
        else f.submit(id);
        auto callback=f.context.pending;
        check(callback && f.endpoint->receipt->result()=="busy32r2-"+id &&
              !f.m.writeCalls && !f.context.setSelectionCalls,"view change starts with one queued claim");
        // Change only the view. Do not revoke the lease, change focus or reconnect.
        auto replaceView=[&] { f.context.testView=&other; };
        if (when==Change::BeforeInsert) f.context.afterInsertQuery=replaceView;
        else if (when==Change::BeforeSelection) f.context.afterSelection=replaceView;
        else if (when==Change::AfterInsert) f.m.afterWrite=replaceView;
        else replaceView();
        check(f.context.drain()==E_ABORT && f.context.testView==&other,"stale view must stop the callback");
        f.endpoint->tick();
        const bool partial=when==Change::AfterInsert;
        const auto result=(partial ? "closed32r2-" : "none32r2-")+id;
        f.expect(result.c_str(),true,f.sequence);
        f.context.testView=&f.manager.document.view;
        check(callback->DoEditSession(73)==E_ABORT && f.endpoint->receipt->result()==result &&
              f.endpoint->receipt->possibleEffect==partial && f.context.requestCalls==1 &&
              f.context.inserts==(partial ? 1u : 0u) && f.m.writeCalls==(partial ? 1u : 0u) &&
              f.m.writes==(partial ? 1u : 0u) && f.m.text==(partial ? L"abnew" : L"ab") &&
              f.m.first==2 && f.m.last==2 && !f.context.setSelectionCalls && !f.m.selections,
              "returning to the original view cannot replay or erase a partial write");
        if (partial) { f.reconnect(); f.proof("unverified",false); }
    }
}

void closedEvidence32r2() {
    ProtectedFixture mixed;
    mixed.send("reserve32"); mixed.expect("unsupported",false,mixed.sequence);
    check(!mixed.endpoint->unused && !mixed.context.requestCalls,"reject old protocol before reservation");
    for (bool failRead : {false,true}) {
        Document b;
        ProtectedFixture f;
        f.context.synchronousEdit=true;
        f.m.text=L"a7b"; f.m.first=f.m.last=3;
        f.context.normalizeActive=!failRead;
        f.context.failReadback=failRead;
        bool nested=false;
        f.context.beforeRequestReturn=[&] {
            auto proof=f.endpoint->receipt;
            proof->publish();
            nested=!proof->finished() && proof->running;
        };
        auto id=f.reserve();
        f.send("edit32r2",{{"text",""},{"key","ArrowLeft"},{"extend",true},{"recoveryId",id}});
        f.endpoint->tick();
        f.expect(("closed32r2-"+id).c_str(),true,f.sequence);
        check(nested && f.endpoint->receipt->callbackResult==(failRead ? E_ACCESSDENIED : E_UNEXPECTED),
              "no early seal, preserve readback error");
        f.manager.alternate=&b; f.reconnect(); f.proof("unverified",false); f.settle(id,false);
        f.manager.alternate=nullptr; f.reconnect(); f.proof("closed32r2-"+id);
        f.submit(id); f.expect("unverified",false,f.sequence);
        f.proof("closed32r2-"+id); f.settle(id); f.reconnect(); f.settle(id);
        check(f.m.text==L"a7b" && !f.m.writeCalls && f.m.first==2 && f.m.last==3 &&
              f.m.active==(failRead ? TF_AE_START : TF_AE_END) && f.context.setSelectionCalls==1 &&
              f.m.selections==1 && !b.context.m.writeCalls && !b.context.setSelectionCalls,
              "lost reply, A-B-A and repeated ACK never repeat selection");
    }
    ProtectedFixture f;
    f.m.text=L"ab"; f.m.first=f.m.last=2;
    const auto id=f.reserve();
    f.send("edit32r2",{{"text",""},{"key","ArrowLeft"},{"extend",true},{"recoveryId",id}});
    auto old=f.context.pending;
    bool held=false;
    f.context.afterSelection=[&] {
        if (!f.context.setSelectionCalls) return;
        auto proof=f.endpoint->receipt;
        f.endpoint->invalidate();
        proof->publish();
        held=proof->result()=="busy32r2-"+id && old->DoEditSession(73)==E_ABORT;
    };
    f.context.normalizeActive=true;
    check(f.context.drain()==E_UNEXPECTED && held,"reentrant revoke cannot seal an active write");
    f.reconnect(); f.proof("closed32r2-"+id);
    f.settle(id);
    check(old->DoEditSession(73)==E_ABORT && f.m.text==L"ab" && f.m.first==1 && f.m.last==2 &&
          f.m.selections==1 && !f.m.writeCalls,"asynchronous claim cannot be reused");
}

void protectedRanges32() {
    memoryClipboard32={};
    ProtectedFixture f;
    f.context.synchronousEdit=true;
    f.m.text=L"A\U0001f642中B"; f.m.first=f.m.last=3;
    f.rangeEdit("Backspace");
    check(f.m.text==L"A中B" && f.m.first==1 && f.m.last==1 && f.m.writeCalls==1,"scalar backspace");
    f.rangeEdit("ArrowRight",true);
    check(f.m.first==1 && f.m.last==2 && f.m.active==TF_AE_END,"selection span");
    f.rangeEdit("CopyText");
    check(memoryClipboard32.writes==1 && memoryClipboard32.value==L"中" && f.m.writeCalls==1,"copy only");
    f.rangeEdit("Delete");
    check(f.m.text==L"AB" && f.m.first==1 && f.m.last==1 && f.m.writeCalls==2,"delete selection");
    f.rangeEdit("PasteText");
    check(f.m.text==L"A中B" && f.m.first==2 && f.m.last==2 && f.m.writeCalls==3 && f.context.inserts==1,"plain paste once");
    f.rangeEdit("Delete");
    check(f.m.text==L"A中" && f.m.first==2 && f.m.last==2 && f.m.writeCalls==4,"forward delete");
    f.rangeEdit("Delete",false,"none32r2-");
    f.rangeEdit("CopyText",false,"none32r2-");
    memoryClipboard32.busy=true;
    f.rangeEdit("PasteText",false,"none32r2-");
    memoryClipboard32.busy=false;
    memoryClipboard32.value.assign(plainLimit+1,L'x');
    f.rangeEdit("PasteText",false,"none32r2-");
    check(f.m.writeCalls==4 && memoryClipboard32.writes==1,"refusal made no edits");
    f.rangeEdit("SelectAll");
    memoryClipboard32.value=L"甲乙";
    f.rangeEdit("PasteText");
    check(f.m.text==L"甲乙" && f.m.first==2 && f.m.last==2 && f.m.writeCalls==5,"replacement after refusal");
    f.m.text=L"ab\rcd"; f.m.first=f.m.last=1;
    f.context.testView=nullptr; // retain the original no-geometry navigation fixture
    f.rangeEdit("LineDown",true);
    check(f.m.first==1 && f.m.last==4 && f.m.active==TF_AE_END,"extend to next line");
    f.rangeEdit("LineStart");
    check(f.m.first==3 && f.m.last==3,"line start");
    f.rangeEdit("ArrowLeft");
    check(f.m.first==2 && f.m.last==2 && f.m.writeCalls==5,"caret only");
    f.rangeEdit("ArrowLeft",true);
    check(f.m.first==1 && f.m.last==2 && f.m.active==TF_AE_START,"backward selection");
    // The no-geometry navigation case ends here. A follow-up proof for
    // clipboard failure requires the same active view from reservation on.
    f.context.testView=&f.manager.document.view;
    memoryClipboard32.failAfterEmpty=true;
    f.rangeEdit("CopyText",false,nullptr);
    check(memoryClipboard32.writes==2 && f.m.writeCalls==5,"clipboard partial, no new write");
    memoryClipboard32={};
    ProtectedFixture stopped;
    stopped.m.text=L"ab"; stopped.context.synchronousEdit=true;
    const auto token=stopped.reserve();
    stopped.send("edit32r2",{{"text",""},{"key","Delete"},{"extend",false},{"recoveryId",token},
        {"holdWindow",uint64_t(1)},{"hold",uint64_t(7)},{"holdStart",uint64_t(1)}});
    stopped.expect(("none32r2-"+token).c_str(),true,stopped.sequence);
    check(!stopped.context.requestCalls && !stopped.m.writeCalls,"stale hold cannot fall back");
    ProtectedFixture swallowed;
    swallowed.context.synchronousEdit=true; swallowed.m.text=L"ab"; swallowed.m.discardDeletion=true;
    swallowed.rangeEdit("Delete",false,"closed32r2-");
    check(swallowed.m.text==L"ab" && swallowed.m.writeCalls==1,"discarded deletion has no success proof");
    ProtectedFixture stationary;
    stationary.context.synchronousEdit=true; stationary.m.text=L"ab"; stationary.m.discardSelection=true;
    stationary.rangeEdit("ArrowRight",false,"closed32r2-");
    check(!stationary.m.first && stationary.context.setSelectionCalls==1,"discarded caret has no success proof");
}

struct PhysicalSink final : FakeCom<ITfCompositionSink> {
    STDMETHODIMP OnCompositionTerminated(TfEditCookie,ITfComposition*) override {return S_OK;}
};
void physicalCommit32() {
    using namespace yime::experiment;
    Context ctx; PhysicalSink sink; ITfComposition* active=nullptr;
    bool terminating=false; uint64_t epoch=0; unsigned notified=0;
    BrokerUpdate update; update.commit="old";
    auto notify=[](void* target,ITfContext*,const BrokerUpdate&,HRESULT) noexcept {
        ++*static_cast<unsigned*>(target);
    };
    ctx.expectedFlags=TF_ES_ASYNC|TF_ES_READWRITE;
    check(ApplyBrokerUpdateToContext(&ctx,1,&sink,&active,&terminating,update,nullptr,nullptr,
        true,notify,&notified,nullptr,&epoch)==TF_S_ASYNC,"queued old physical update");
    auto old=ctx.pending; ctx.pending.Reset();
    update.commit="new"; ctx.synchronousEdit=true;
    ctx.expectedFlags=TF_ES_SYNC|TF_ES_READWRITE;
    ctx.setSelectionResult=E_FAIL;
    PhysicalEditResult outcome;
    const HRESULT hr=ApplyBrokerUpdateToContext(&ctx,1,&sink,&active,&terminating,update,
        nullptr,nullptr,false,nullptr,nullptr,nullptr,&epoch,&outcome);
    unsigned forwarded=0;
    if (!outcome.consume(hr)) ++forwarded;
    check(FAILED(hr) && outcome.attempted && !forwarded && ctx.setSelectionCalls==1 &&
          ctx.m.writeCalls==1 && ctx.m.text==L"new","post-write failure consumed");
    check(old->DoEditSession(73)==E_ABORT && !notified && ctx.m.text==L"new" &&
        ctx.m.writeCalls==1 && ctx.inserts==1,"late completion fenced");
    ctx.synchronousEdit=false; ctx.expectedFlags=TF_ES_ASYNC|TF_ES_READWRITE;
    ctx.setSelectionResult=S_OK; ctx.m.afterWrite=[&]{++epoch;};
    check(ApplyBrokerUpdateToContext(&ctx,1,&sink,&active,&terminating,update,nullptr,nullptr,
        true,notify,&notified,nullptr,&epoch)==TF_S_ASYNC,"queued reentrant commit");
    auto duplicate=ctx.pending;
    check(ctx.drain()==E_ABORT && duplicate->DoEditSession(73)==E_ABORT &&
        ctx.m.writeCalls==2 && ctx.setSelectionCalls==1 && !notified,"old completion cannot refresh new state");
}

void heldKeysRequireLiveContact() {
    check(interruptsHold(WM_POINTERDOWN) && interruptsHold(WM_TOUCH) && interruptsHold(WM_LBUTTONDOWN) &&
          !interruptsHold(WM_KEYDOWN) && !interruptsHold(WM_MOUSEMOVE), "only a host pointer action interrupts");
    KeyFixture f;
    static bool live;
    f.endpoint->keys.live=[](const HoldContact& h,HANDLE,HHOOK) noexcept {
        return live && h.token==4 && h.started==42 && h.window==reinterpret_cast<HWND>(uintptr_t(37));
    };
    auto repeat=[&]{ f.send("key",{{"key","Backspace"},{"holdWindow",37u},{"hold",4u},{"holdStart",42u}}); };
    live=false;repeat();f.expect(HoldStopped,true,2);
    check(keyWorld.sends.empty(),"released before host dispatch");
    live=true;repeat();live=false;
    check(f.take(VK_BACK,true) && f.take(VK_BACK,false),"release before key pickup vetoes the pair");
    f.endpoint->tick();f.expect(HoldStopped,true,3);
    live=true;repeat();
    check(!f.take(VK_BACK,true),"active repeat");
    live=false;
    check(!f.take(VK_BACK,false),"UP follows its accepted DOWN");
    f.endpoint->tick();f.expect("delivered",true,4);
    f.key();check(!f.take(VK_LEFT,true) && !f.take(VK_LEFT,false),"ordinary tap still works");
    f.endpoint->tick();f.expect("delivered",true,5);
    auto forward=[&]{ f.send("key",{{"key","Delete"},{"holdWindow",37u},{"hold",4u},{"holdStart",42u}}); };
    live=true;forward();
    check(!f.take(VK_DELETE,true) && !f.take(VK_DELETE,false),"held Delete without modifiers");
    f.endpoint->tick();f.expect("delivered",true,6);
    forward();live=false;
    check(f.take(VK_DELETE,true) && f.take(VK_DELETE,false),"forward deletion stops on release");
    f.endpoint->tick();f.expect(HoldStopped,true,7);
    check(f.untouched(),"held keys do not mutate text through another route");
}
void heldKeysRequireTheOriginalFocusAtPickup() {
    static bool live;
    struct Key { const char* name; WORD vk; };
    const Key keys[]{{"Backspace",VK_BACK},{"Delete",VK_DELETE},{"ArrowLeft",VK_LEFT},
                     {"ArrowRight",VK_RIGHT},{"LineUp",VK_UP},{"LineDown",VK_DOWN}};
    for (const auto& [name,vk] : keys) {
        auto start = [&](KeyFixture& f) {
            live=true;
            f.endpoint->keys.live=[](const HoldContact&,HANDLE,HHOOK) noexcept {return live;};
            changingIdentity=fakeForeground();
            f.endpoint->lease->foreground=changedForeground;
            f.send("key",{{"key",name},{"holdWindow",37u},{"hold",4u},{"holdStart",42u}});
            check(f.endpoint->memoryResponse.is_null() && keyWorld.sends.size()==f.sequence-1,
                  "one registered held key per request");
        };
        auto takeWith = [&](KeyFixture& f,ITfContext* receiver) {
            keyWorld.extra=keyWorld.tag;
            const bool veto=f.endpoint->hostKeyEvent(vk,true,true,receiver);
            keyWorld.extra=0;
            return veto;
        };
        {   KeyFixture f;
            for (unsigned i=0;i<7;++i) {
                keyWorld.now=1000+40*i;
                start(f);
                check(!f.take(vk,true,1,false) && !f.take(vk,true,9),"original focus at 10 ms");
                check(!f.take(vk,false,0,false) && !f.take(vk,false),"UP follows accepted DOWN");
                f.endpoint->tick();f.expect("delivered",true,2+i);
            }
            check(f.untouched(),"no secondary edit route during repeats");
        }
        enum Change { Focus, Window, Owner, Top, Receiver, Missing, Revoked, Released, Expired,
                      Modifier, DuringFocus, DuringTime, DuringRevocation, Nested, TraceAway };
        for (auto change : {Focus,Window,Owner,Top,Receiver,Missing,Revoked,Released,Expired,
                            Modifier,DuringFocus,DuringTime,DuringRevocation,Nested,TraceAway}) {
            KeyFixture f;Context other;start(f);
            auto away=[] { changingIdentity.focus=reinterpret_cast<HWND>(3); };
            if (change==TraceAway) away();
            check(!f.take(vk,true,1,false),"observer cannot consume the key");
            ITfContext* receiver=&f.context;
            const char* why=nullptr;
            bool nestedVeto=false;
            switch(change) {
            case Focus: away();why="focus-changed";break;
            case Window: changingIdentity.window=reinterpret_cast<HWND>(4);why="foreground-changed";break;
            case Owner: ++changingIdentity.thread;why="focus-owner-mismatch";break;
            case Top: f.manager.document.replaced=true;why="no-top-context";break;
            case Receiver: receiver=&other;why="context-changed";break;
            case Missing: receiver=nullptr;why="context-changed";break;
            case Revoked: f.endpoint->invalidate();why="lease-inactive";break;
            case Released: live=false;break;
            case Expired: keyWorld.now+=10;break;
            case Modifier: keyWorld.modifier=true;break;
            case DuringFocus: f.context.afterStatus=away;why="focus-changed";break;
            case DuringTime: f.context.afterStatus=[] {keyWorld.now+=10;};break;
            case DuringRevocation: f.context.afterStatus=[&] {f.endpoint->invalidate();};why="lease-inactive";break;
            case Nested: f.context.afterStatus=[&] {nestedVeto=f.take(vk,true);};break;
            case TraceAway: changingIdentity=fakeForeground();why="focus-changed";break;
            }
            check(takeWith(f,receiver),"trace permission cannot survive a change");
            f.context.afterStatus={};
            if (change==Nested) check(nestedVeto,"reentrant DOWN vetoed");
            changingIdentity=fakeForeground();live=true;keyWorld.modifier=false;
            check(f.take(vk,true) && f.take(vk,false),"veto remains after focus returns");
            f.endpoint->tick();
            if (why) f.expect("key-rejected",false,2,why);
            else if (change==Expired || change==DuringTime) f.expect(HostKeyExpired,true,2);
            else if (change==Modifier) f.expect(HostKeyModifier,true,2);
            else f.expect(HoldStopped,true,2);
            check(f.untouched() && keyWorld.sends.size()==1,"veto never retries or mutates text");
        }
        for (bool canVetoUp : {false,true}) {
            KeyFixture f;start(f);
            check(!f.take(vk,true,1,false) && !f.take(vk,false,1,canVetoUp),"no cancellable DOWN");
            f.endpoint->tick();f.expect("unknown",false,2);
            check(f.endpoint->closeAfterWrite && f.untouched(),"trace alone cannot continue a hold");
        }
        {   KeyFixture f;Context other;start(f);
            check(!f.take(vk,true,1) && takeWith(f,&other) && f.take(vk,false),"second DOWN rechecks focus");
            f.endpoint->tick();f.expect("unknown",false,2);
        }
        {   KeyFixture f;start(f);
            check(!f.take(vk,true,1,false) && !f.take(vk,false) && f.take(vk,true),"no grant after release");
            f.endpoint->tick();f.expect("unknown",false,2);
        }
    }
}
void shortcutsAreScopedAndBalanced() {
    {
        CopyTrace t{};
        t.before=5; t.downs=t.ups=1; t.inserted=t.checked=true;
        check(t.eligible(6,true) && !t.eligible(5,true) && !t.eligible(6,false) &&
              !t.eligible(0,true),"clipboard sequence and ownership");
        t.after=6;
        check(!t.eligible(7,true),"clipboard replaced during wait");
        t.tested=true;
        check(!t.eligible(6,true),"no observation after cancellable callback");
        t.tested=false; ++t.downs;
        check(!t.eligible(6,true),"duplicate trace");
        t.since=100;
        check(t.timely(150,10000) && !t.timely(151,10000) && !t.timely(99,10000),"copy deadline");
        CopyState focus;
        focus.observe(false,true);
        check(focus.status==CopyState::Suspect,"unconfirmed event requires recheck");
        focus.observe(true,true);
        check(focus.status==CopyState::Revoked,"foreground round trip");
        CopyState lost;
        lost.observe(false,false); lost.observe(true,true);
        check(lost.status==CopyState::Revoked,"focus loss remains revoked");
    }
    struct Example { const char* name; WORD mod, vk; };
    const Example examples[]{
        {"CtrlA",VK_CONTROL,'A'},{"CtrlC",VK_CONTROL,'C'},{"CtrlX",VK_CONTROL,'X'},
        {"CtrlV",VK_CONTROL,'V'},{"CtrlZ",VK_CONTROL,'Z'},{"CtrlY",VK_CONTROL,'Y'},
        {"CtrlS",VK_CONTROL,'S'},{"ShiftLeft",VK_SHIFT,VK_LEFT},{"ShiftRight",VK_SHIFT,VK_RIGHT},
        {"ShiftUp",VK_SHIFT,VK_UP},{"ShiftDown",VK_SHIFT,VK_DOWN}};
    for (const auto& [name,mod,vk] : examples) {
        KeyFixture f; f.key(name);
        check(keyWorld.chord.size()==4 && keyWorld.sends.empty(),"one balanced shortcut");
        for (int i=0;i<4;++i) {
            auto& e=keyWorld.chord[i];
            bool target = i==1 || i==2;
            check(e.type==INPUT_KEYBOARD && e.ki.wVk==(target?vk:mod) && e.ki.dwExtraInfo==keyWorld.tag &&
                  ((e.ki.dwFlags & KEYEVENTF_EXTENDEDKEY)!=0)==(target && mod==VK_SHIFT) &&
                  ((e.ki.dwFlags & KEYEVENTF_KEYUP)!=0)==(i>=2),"modifier, target and releases");
        }
        check(!f.take(mod,true) && !f.endpoint->hostKey.down,"modifier is not delivery");
        keyWorld.active=mod;
        check(!f.take(vk,true,0,false) && !f.take(vk,true,10) && !f.take(vk,false),"valid shortcut");
        f.endpoint->tick();f.expect("delivered",true,2);
        check(!f.take(mod,false) && f.untouched(),"late modifier release and no TSF rewrite");
    }
    for (UINT n=0; n<4; ++n) {
        KeyFixture f; keyWorld.count=n;f.key("CtrlX");
        f.expect(n ? "unknown" : "key-not-sent",!n,2);
        check(keyWorld.chord.size()==(n==0?4:n==2?6:5),"partial sends balance only missing releases");
        for (size_t i=4;i<keyWorld.chord.size();++i)
            check((keyWorld.chord[i].ki.dwFlags & KEYEVENTF_KEYUP)!=0,"never retry a press");
        check(f.untouched(),"no second route");
    }
    { KeyFixture f;keyWorld.targetHeld=true;f.key("CtrlV");f.expect(HostKeyModifier,true,2);
      check(keyWorld.chord.empty(),"target key already down"); }
    { KeyFixture f;keyWorld.modifier=true;f.key("CtrlS");f.expect(HostKeyModifier,true,2);
      check(keyWorld.chord.empty(),"physical modifier"); }
    { KeyFixture f;f.key("CtrlA");check(f.take('A',true) && f.take('A',false),"missing Ctrl veto");
      f.endpoint->tick();f.expect(HostKeyModifier,true,2); }
    { KeyFixture f;f.key("CtrlS");keyWorld.active=VK_CONTROL;
      check(f.take('S',true,11) && f.take('S',false),"expired shortcut");f.endpoint->tick();f.expect(HostKeyExpired,true,2); }
    { KeyFixture f;f.key("CtrlX");keyWorld.active=VK_CONTROL;keyWorld.extra=keyWorld.tag;
      check(f.endpoint->hostKeyEvent('X',true,true,nullptr),"wrong receiving context"); }
    { KeyFixture f;static bool live;live=true;
      f.endpoint->keys.live=[](const HoldContact&,HANDLE,HHOOK) noexcept {return live;};
      f.send("key",{{"key","ShiftDown"},{"holdWindow",37u},{"hold",4u},{"holdStart",42u}});
      keyWorld.active=VK_SHIFT;
      check(!f.take(VK_DOWN,true,0,false),"trace only");live=false;
      check(f.take(VK_DOWN,true) && f.take(VK_DOWN,false),"release stops selection");
      f.endpoint->tick();f.expect(HoldStopped,true,2); }
    { KeyFixture f;bool refused=false;
      try {f.send("key",{{"key","CtrlV"},{"holdWindow",37u},{"hold",4u},{"holdStart",42u}});}
      catch(const std::exception&){refused=true;}
      check(refused && keyWorld.chord.empty(),"no Ctrl autorepeat"); }
}
void hostKeysAreDeliveredOnlyAsKeys() {
    struct Name { const char* name; WORD vk; };
    const Name names[]{{"ArrowLeft",VK_LEFT},{"ArrowRight",VK_RIGHT},{"LineUp",VK_UP},
        {"LineDown",VK_DOWN},{"LineStart",VK_HOME},{"LineEnd",VK_END},{"PageUp",VK_PRIOR},{"PageDown",VK_NEXT},
        {"Backspace",VK_BACK},{"Delete",VK_DELETE}};
    KeyFixture f;uint64_t id=1;ULONG_PTR previous=0;
    for(const auto& [name,vk]:names) {
        f.key(name);
        check(f.endpoint->memoryResponse.is_null() && keyWorld.sends.size()==id &&
            keyWorld.sends.back()==std::make_pair(vk,false),"one press and release, no receipt before the host takes it");
        check((keyWorld.tag&HostKeyMarkMask)==HostKeyMark && (keyWorld.tag&~HostKeyMarkMask)!=0 && keyWorld.tag!=previous,
            "each action carries its own mark");
        previous=keyWorld.tag;
        f.endpoint->tick();check(f.endpoint->memoryResponse.is_null(),"an untaken key is not acknowledged");
        // Exactly at the limit is still valid. Test and actual callbacks agree.
        check(!f.take(vk,true,HostKeyValidMs) && !f.take(vk,true,50) && !f.take(vk,false),"a valid key reaches the application");
        f.endpoint->tick();f.expect("delivered",true,++id);
        check(f.untouched() && !f.endpoint->closeAfterWrite && f.endpoint->identity.generation==f.boundGeneration,
            "a host key never becomes a TSF selection or deletion and keeps the session");
    }
    f.edit();check(f.context.drain()==S_OK,"text after a key");f.endpoint->tick();f.expect("applied",true,++id);
    check(f.m.text==L"newkeep" && f.m.writes==1,"confirmed text keeps its TSF route on the same session");

    // Every other key is none of our business; our own stray key is.
    KeyFixture idle;
    check(!idle.endpoint->hostKeyEvent(VK_LEFT,true,true) && !idle.endpoint->hostKeyEvent('A',true,true),
        "hardware and foreign keys pass untouched");
    keyWorld.extra=HostKeyMark|7;
    check(idle.endpoint->hostKeyEvent(VK_LEFT,true,true) && idle.endpoint->hostKeyEvent(VK_LEFT,false,true) &&
        !idle.endpoint->hostKeyEvent(VK_LEFT,true,false),"an unregistered key of ours is withheld where it can be");
    idle.key();const auto tag=keyWorld.tag;keyWorld.extra=tag+1;
    check(idle.endpoint->hostKeyEvent(VK_LEFT,true,true),"another action's mark is withheld");
    keyWorld.extra=tag;check(idle.endpoint->hostKeyEvent(VK_RIGHT,true,true),"the mark does not carry over to another key");
    check(!idle.take(VK_LEFT,true) && !idle.take(VK_LEFT,false),"the registered key itself is unaffected");
    idle.endpoint->tick();idle.expect("delivered",true,2);
    keyWorld.extra=tag;check(idle.endpoint->hostKeyEvent(VK_LEFT,true,true),"a finished mark cannot be used again");

    for(const char* refused:{"Enter","Home","SelectAll","CtrlQ","CtrlW","CtrlShiftS","ShiftDelete",""}) {
        KeyFixture bad;bool threw=false;
        try{bad.key(refused);}catch(const std::exception&){threw=true;}
        check(threw && keyWorld.sends.empty() && bad.untouched(),"only allowlisted commands use the key channel");
    }
    KeyFixture shape;bool threw=false;
    try{shape.send("key",{{"key","ArrowLeft"},{"extend",true}});}catch(const std::exception&){threw=true;}
    check(threw && keyWorld.sends.empty(),"a key request has exactly its six fields");
}
void hostKeysAreWithheldWhenNoLongerValid() {
    {   KeyFixture f;f.key();
        check(f.take(VK_LEFT,true,HostKeyValidMs+1) && f.take(VK_LEFT,true) && f.take(VK_LEFT,false),
            "a key that waited too long is withheld, press and release alike");
        f.endpoint->tick();f.expect(HostKeyExpired,true,2);
        check(f.untouched() && !f.endpoint->closeAfterWrite && f.endpoint->identity.generation==f.boundGeneration,
            "an expired key is a known no-op that keeps the session");
        f.key("Delete");check(!f.take(VK_DELETE,true,1) && !f.take(VK_DELETE,false),"the next key is judged on its own");
        f.endpoint->tick();f.expect("delivered",true,3);
    }
    {   KeyFixture f;keyWorld.modifier=true;f.key("Delete");
        f.expect(HostKeyModifier,true,2);check(keyWorld.sends.empty(),"no key is sent under a held modifier");
        keyWorld.modifier=false;f.key("Delete");keyWorld.modifier=true;
        check(f.take(VK_DELETE,true) && f.take(VK_DELETE,false),"a modifier pressed before the key is taken withholds it");
        f.endpoint->tick();f.expect(HostKeyModifier,true,3);check(!f.endpoint->closeAfterWrite,"modifier refusal keeps the session");
    }
    {   KeyFixture f;f.key();
        changingIdentity=fakeForeground();changingIdentity.focus=reinterpret_cast<HWND>(3);
        f.endpoint->lease->foreground=changedForeground;
        check(f.take(VK_LEFT,true) && f.take(VK_LEFT,false),"a key taken after the focus moved is withheld");
        f.endpoint->tick();f.expect("key-rejected",false,2,"focus-changed");
        check(f.untouched() && f.endpoint->closeAfterWrite && !f.endpoint->lease->active,
            "a withheld key ends the session without touching the document");
    }
    {   KeyFixture f;f.key();f.endpoint->invalidate();
        check(f.take(VK_LEFT,true) && f.take(VK_LEFT,false),"a key registered before a revocation is withheld");
        f.endpoint->tick();f.expect("key-rejected",false,2,"lease-inactive");
        check(f.endpoint->memoryResponse.at("generation").get<uint64_t>()>f.boundGeneration,"the reply names the new generation");
    }
    {   KeyFixture f;++f.boundGeneration;f.key();
        f.expect("key-rejected",false,2,"stale-generation");
        check(keyWorld.sends.empty() && f.endpoint->closeAfterWrite,"a stale request sends no key");
    }
    {   KeyFixture f;f.key();const auto tag=keyWorld.tag;f.endpoint->listen();
        keyWorld.extra=tag;
        check(f.endpoint->hostKeyEvent(VK_LEFT,true,true) && f.endpoint->memoryResponse.is_null(),
            "a key outliving its connection is withheld and unreported");
    }
}
void hostKeyOutcomeIsUnknownUnlessObserved() {
    {   KeyFixture f;keyWorld.inserted=0;f.key();f.expect("key-not-sent",true,2);
        check(keyWorld.sends.size()==1 && !f.endpoint->closeAfterWrite && !f.endpoint->hostKey.tag,
            "a refused injection is a known no-op");
    }
    {   KeyFixture f;keyWorld.inserted=1;f.key();f.expect("unknown",false,2);
        check(keyWorld.sends.size()==2 && keyWorld.sends[1]==std::make_pair(WORD(VK_LEFT),true) && f.endpoint->closeAfterWrite,
            "a half-sent key is released once and never reported as known");
        keyWorld.extra=keyWorld.tag;
        check(f.endpoint->hostKeyEvent(VK_LEFT,true,true),"the half-sent press is withheld if it arrives here");
    }
    {   KeyFixture f;f.key();f.endpoint->tick();
        check(f.endpoint->memoryResponse.is_null(),"waiting is not an outcome");
        f.endpoint->hostKey.deadline=0;f.endpoint->tick();f.expect("unknown",false,2);
        check(f.endpoint->closeAfterWrite && f.untouched(),"a key no callback saw may have gone anywhere");
    }
    {   KeyFixture f;f.key();
        check(!f.take(VK_LEFT,false),"a release without its press");
        f.endpoint->tick();f.expect("unknown",false,2);
    }
    {   // An observer that cannot withhold the key cannot make a refusal true.
        KeyFixture f;f.key();
        check(!f.take(VK_LEFT,true,HostKeyValidMs+1,false) && !f.take(VK_LEFT,false,0,false),"a trace only watches");
        f.endpoint->tick();f.expect("unknown",false,2);
        KeyFixture seen;seen.key();
        check(!seen.take(VK_LEFT,true,1,false) && !seen.take(VK_LEFT,false,0,false),"a valid key seen only by the trace");
        seen.endpoint->tick();seen.expect("delivered",true,2);
        // The trace runs first. The decision it made also binds the key sink.
        KeyFixture both;both.key();
        check(!both.take(VK_LEFT,true,HostKeyValidMs+1,false) && both.take(VK_LEFT,true,-HostKeyValidMs) &&
            both.take(VK_LEFT,false),"one decision per key, however often it is seen");
        both.endpoint->tick();both.expect(HostKeyExpired,true,2);
    }
}
}
static void trayFocusIsDisplayOnly() {
    DispatcherFixture f;
    auto& endpoint = *f.endpoint;
    endpoint.window = CreateWindowExW(0, L"STATIC", L"", 0, 0, 0, 0, 0, HWND_MESSAGE, nullptr, nullptr, nullptr);
    check(endpoint.window != nullptr, "disposable tray focus message window");
    auto expect = [&](ULONG_PTR hint) {
        endpoint.publishTrayFocus();
        check(reinterpret_cast<ULONG_PTR>(GetPropW(endpoint.window, YIME_TOUCH_FRONTEND_PREFIX_W L"TrayFocus")) == hint,
              "tray hint must match active key and thread focus");
        check(f.m.writes == 0 && !endpoint.lease, "tray hint cannot bind or commit");
    };
    expect(1);
    f.eligibility->keyFocused = false; expect(2);
    f.eligibility->keyFocused = true; f.eligibility->threadFocused = false; expect(2);
    f.eligibility->threadFocused = true; expect(1);
    f.eligibility->alive = false; expect(2);
}

int main() {
    try {
        trayFocusIsDisplayOnly();
        actualEligibilityQueries();edits();fourBoardEdits();selectionFailuresAndSelectedBackspace();limitedRangeCharacterization();
        diagnosticsAreOptionalAndContentFree();diagnosticsDescribeLimitedRanges();
        focusedChildLease();failures();reentrantRevocation();readonlyStatusAndEpochs();
        eligibilityRevokesDelayedEdits();newBindingDoesNotReviveOldCallback();selectionReadReentrancy();continuousConfirmedText();
        protectedDelivery32();reviewIdentity32r2();queuedViewChange32r2();closedEvidence32r2();physicalCommit32();protectedRanges32();
        terminalChecks();delayedApplicationCommandIsNotTerminal();singleParagraphEnter();dispatcherRequestCompletionPaths();requestReturnReentrancyKeepsOriginalLease();
        statusQueryReentrancyKeepsOriginalObservation();bindingQueryOutputsCannotTargetReentrantBinding();
        dispatcherDeleteFailuresStayUnknown();dispatcherDeleteReadbackAndRecovery();
        navigationDiagnostics();dispatcherDiagnosticsPreserveV2();requestDiagnosticsDistinguishSessionResultAvailability();
        pendingDiagnosticPollsStayQuietUntilRejection();rejectedEditDoesNotInheritPreviousDiagnosticResult();
        diagnosticEnvironmentRequiresExactOptIn();diagnosticBudgetIsSharedAndFailureSafe();
        actualDispatcherV2Contract();dispatcherStaleIdentityAndNoRevival();dispatcherUnknownAndEligibility();
        heldKeysRequireLiveContact();
        heldKeysRequireTheOriginalFocusAtPickup();
        shortcutsAreScopedAndBalanced();hostKeysAreDeliveredOnlyAsKeys();hostKeysAreWithheldWhenNoLongerValid();hostKeyOutcomeIsUnknownUnlessObserved();
        check(moduleRefs==0,"module lifetime leak");
        std::cout<<"PASS delivery32: range readback, plain clipboard fixture, bound release ACK, sealed receipts, late callbacks, original document, physical single write\n";
        std::cout<<"PASS frontend edits: memory TSF, actual profile/thread eligibility queries, actual v2 dispatcher/status/epochs, "
            "A-B-A revocation, Unicode, selection/limited-range characterization, request/callback completion, "
            "delayed/reentrant revocation, write/post-write failure, independent delete readback and recovery, "
            "optional bounded content-free diagnostics; no native-host acceptance\n";
        return 0;
    } catch(const std::exception& e) { std::cerr<<e.what()<<'\n';return 1; }
}
