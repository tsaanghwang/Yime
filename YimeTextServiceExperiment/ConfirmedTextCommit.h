#pragma once

#include <msctf.h>
#include <wrl/client.h>
#include <climits>
#include <string>

namespace yime::experiment {

// One confirmed commit without a live TSF composition. The edit session owns
// the cookie. Never repeat the mutation, including after a caret failure.
enum class InsertedRange { Required, AllowMissing };
enum class CommitStep { Query, Insert, Collapse, Select };

template<class Valid, class Observe>
HRESULT CommitConfirmedText(ITfContext* context, TfEditCookie cookie, const std::wstring& text,
                            InsertedRange policy, Valid valid, Observe observe,
                            bool beforeClosingMark = false,
                            bool (*verify)(ITfContext*, TfEditCookie, ITfRange*, const std::wstring&, bool) = nullptr) {
    if (!context || text.size() > LONG_MAX) return E_INVALIDARG;
    Microsoft::WRL::ComPtr<ITfInsertAtSelection> insertion;
    HRESULT hr = context->QueryInterface(IID_PPV_ARGS(&insertion));
    observe(CommitStep::Query, hr);
    if (FAILED(hr)) return hr;
    if (hr != S_OK || !insertion) return E_UNEXPECTED;

    // QueryInterface and every subsequent host call may reenter the service.
    if (!valid()) return E_ABORT;
    Microsoft::WRL::ComPtr<ITfRange> inserted;
    hr = insertion->InsertTextAtSelection(cookie, 0, text.data(),
                                          static_cast<LONG>(text.size()), &inserted);
    observe(CommitStep::Insert, hr);
    if (FAILED(hr)) return hr;
    if (hr != S_OK) return E_UNEXPECTED;
    // Preserve the existing broker contract for stores returning no range.
    // The touch endpoint needs a known caret before accepting a further edit.
    if (!inserted) return policy == InsertedRange::AllowMissing ? S_OK : E_UNEXPECTED;
    if (!valid()) return E_ABORT;
    if (verify && (!verify(context,cookie,inserted.Get(),text,false) || !valid())) return E_UNEXPECTED;
    // Paired punctuation places the caret inside the inserted range. This
    // is still one mutation and one selection on the original edit cookie.
    if (beforeClosingMark) {
        LONG moved = 0;
        hr = inserted->ShiftEnd(cookie, -1, &moved, nullptr);
        if (hr != S_OK || moved != -1) return FAILED(hr) ? hr : E_UNEXPECTED;
        if (!valid()) return E_ABORT;
    }
    hr = inserted->Collapse(cookie, TF_ANCHOR_END);
    observe(CommitStep::Collapse, hr);
    if (FAILED(hr)) return hr;
    if (hr != S_OK) return E_UNEXPECTED;

    if (!valid()) return E_ABORT;
    TF_SELECTION selection{};
    selection.range = inserted.Get();
    selection.style.ase = TF_AE_NONE;
    hr = context->SetSelection(cookie, 1, &selection);
    observe(CommitStep::Select, hr);
    if (verify && hr==S_OK && (!valid() || !verify(context,cookie,inserted.Get(),text,true))) return E_UNEXPECTED;
    return SUCCEEDED(hr) && hr != S_OK ? E_UNEXPECTED : hr;
}

}  // namespace yime::experiment
