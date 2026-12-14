// Disposable Windows Actions VM only. No language/default changes, direct TIP
// loading, or text submission. Activate only the exact profile in this process.
#include <windows.h>
#include <msctf.h>
#include <wrl/client.h>
#include <iostream>
#include <string>
#include "YimeTextServiceIds.h"

using Microsoft::WRL::ComPtr;
namespace {
constexpr LANGID zhCN = 0x0804;

bool hasEnv(const wchar_t* key, const wchar_t* expected) {
    wchar_t buffer[128]{};
    DWORD length = GetEnvironmentVariableW(key, buffer, 128);
    return length && length < 128 && std::wstring(buffer, length) == expected;
}
bool exact(const TF_INPUTPROCESSORPROFILE& p) {
    return p.dwProfileType == TF_PROFILETYPE_INPUTPROCESSOR && p.langid == zhCN &&
           IsEqualGUID(p.clsid, CLSID_YimeTextServiceExperiment) &&
           IsEqualGUID(p.guidProfile, GUID_YimeTextServiceExperimentProfile);
}
HRESULT logResult(const char* key, HRESULT hr) {
    std::cout << key << "=0x" << std::hex << static_cast<unsigned long>(hr) << std::dec << std::endl;
    return hr;
}
void enumerate(ITfInputProcessorProfileMgr* manager, LANGID language) {
    ComPtr<IEnumTfInputProcessorProfiles> profiles;
    if (logResult(language ? "enum_zhcn" : "enum_all", manager->EnumProfiles(language, &profiles)) != S_OK || !profiles) return;
    unsigned count = 0;
    for (unsigned i = 0; i < 4096; ++i) {
        TF_INPUTPROCESSORPROFILE p{};
        ULONG fetched = 0;
        const HRESULT hr = profiles->Next(1, &p, &fetched);
        if (hr == S_FALSE && fetched == 0) {
            std::cout << (language ? "enum_zhcn_exact=" : "enum_all_exact=") << count << std::endl;
            return;
        }
        if (hr != S_OK || fetched != 1) break;
        if (exact(p)) ++count;
    }
    std::cout << "enum_incomplete" << std::endl;
}
int run() {
    ComPtr<ITfInputProcessorProfileMgr> profiles;
    if (logResult("profile_manager", CoCreateInstance(CLSID_TF_InputProcessorProfiles, nullptr,
        CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&profiles))) != S_OK) return 2;
    ComPtr<ITfInputProcessorProfiles> languages;
    if (logResult("language_manager", profiles.As(&languages)) != S_OK) return 2;
    LANGID current = 0;
    logResult("get_current_language", languages->GetCurrentLanguage(&current));
    std::cout << "tsf_language=0x" << std::hex << current
              << " thread_hkl_language=0x" << LOWORD(reinterpret_cast<ULONG_PTR>(GetKeyboardLayout(0))) << std::dec << std::endl;
    enumerate(profiles.Get(), 0);
    enumerate(profiles.Get(), zhCN);
    TF_INPUTPROCESSORPROFILE candidate{};
    const HRESULT found = logResult("get_exact_profile", profiles->GetProfile(TF_PROFILETYPE_INPUTPROCESSOR,
        zhCN, CLSID_YimeTextServiceExperiment, GUID_YimeTextServiceExperimentProfile, nullptr, &candidate));
    BOOL enabled = FALSE;
    logResult("get_enabled", languages->IsEnabledLanguageProfile(CLSID_YimeTextServiceExperiment,
        zhCN, GUID_YimeTextServiceExperimentProfile, &enabled));
    std::cout << "enabled=" << (enabled != FALSE) << std::endl;
    if (found != S_OK || !exact(candidate)) return 3;

    ComPtr<ITfThreadMgrEx> tm;
    if (logResult("thread_manager", CoCreateInstance(CLSID_TF_ThreadMgr, nullptr, CLSCTX_INPROC_SERVER,
        IID_PPV_ARGS(&tm))) != S_OK) return 2;
    TfClientId client = TF_CLIENTID_NULL;
    if (logResult("activate_thread_manager", tm->ActivateEx(&client,
        TF_TMAE_NOACTIVATETIP | TF_TMAE_NOACTIVATEKEYBOARDLAYOUT)) != S_OK) return 2;
    const auto activated = logResult("activate_process_profile", profiles->ActivateProfile(TF_PROFILETYPE_INPUTPROCESSOR,
        zhCN, CLSID_YimeTextServiceExperiment, GUID_YimeTextServiceExperimentProfile, nullptr, TF_IPPMF_FORPROCESS));
    bool verified = false;
    bool clean = true;
    if (activated == S_OK) {
        TF_INPUTPROCESSORPROFILE active{};
        ComPtr<ITfFunctionProvider> provider;
        const ULONGLONG deadline = GetTickCount64() + 1000;
        HRESULT providerResult;
        do {
            MSG message{};
            while (PeekMessageW(&message, nullptr, 0, 0, PM_REMOVE)) {
                TranslateMessage(&message);
                DispatchMessageW(&message);
            }
            provider.Reset();
            providerResult = tm->GetFunctionProvider(CLSID_YimeTextServiceExperiment, &provider);
            if (providerResult == S_OK && provider) break;
            Sleep(10);
        } while (GetTickCount64() < deadline);
        logResult("profile_provider", providerResult);
        verified = logResult("get_active_profile", profiles->GetActiveProfile(GUID_TFCAT_TIP_KEYBOARD, &active)) == S_OK &&
                   exact(active) && providerResult == S_OK && provider;
        provider.Reset();
        clean = logResult("deactivate_process_profile", profiles->DeactivateProfile(TF_PROFILETYPE_INPUTPROCESSOR,
            zhCN, CLSID_YimeTextServiceExperiment, GUID_YimeTextServiceExperimentProfile, nullptr, TF_IPPMF_FORPROCESS)) == S_OK;
    }
    clean = logResult("deactivate_thread_manager", tm->Deactivate()) == S_OK && clean;
    if (!verified || !clean) return 4;
    std::cout << "PASS cn55-process-activation" << std::endl;
    return 0;
}
}
int main() {
    if (!hasEnv(L"GITHUB_ACTIONS", L"true") || !hasEnv(L"RUNNER_ENVIRONMENT", L"github-hosted") ||
        !hasEnv(L"GITHUB_REPOSITORY", L"tsaanghwang/Yime") ||
        !hasEnv(L"GITHUB_REF", L"refs/heads/validation/cn55-registration-20261214")) return 1;
    if (FAILED(logResult("com_initialize", CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED)))) return 2;
    const int result = run();
    CoUninitialize();
    return result;
}
