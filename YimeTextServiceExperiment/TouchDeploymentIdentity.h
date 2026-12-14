#pragma once
// Acceptance constants are compile-time only; the shipping identity remains default.
#ifdef YIME_CN55_ACCEPTANCE
#define YIME_TOUCH_CLSID_TEXT "{472EA1E7-8FD6-473B-A85B-92B6A626C868}"
#define YIME_TOUCH_PROFILE_TEXT "{A941AB87-7D9E-4669-8889-82EF5F562EFA}"
#define YIME_TOUCH_PACKAGE_PRODUCT "yimecore-18u-cn55-acceptance"
#define YIME_TOUCH_BROKER_PRODUCT "YimeCore18uCN55Acceptance"
#define YIME_TOUCH_BROKER_FAMILY_W L"YimeBroker.18uCN55Acceptance.v1."
#define YIME_TOUCH_FRONTEND_PREFIX_W L"Yime18u.CN55Acceptance.Frontend.v2."
#else
#define YIME_TOUCH_CLSID_TEXT "{6DFACE1F-562E-4773-A9D6-D5753A314711}"
#define YIME_TOUCH_PROFILE_TEXT "{1BD904AC-3194-4419-B70A-5574100F18B3}"
#define YIME_TOUCH_PACKAGE_PRODUCT "yimecore-18u"
#define YIME_TOUCH_BROKER_PRODUCT "YimeCore18uTouch"
#define YIME_TOUCH_BROKER_FAMILY_W L"YimeBroker.18uTouch.v1."
#define YIME_TOUCH_FRONTEND_PREFIX_W L"Yime18u.Frontend.v2."
#endif
#define YIME_WIDE_LITERAL_INNER(value) L##value
#define YIME_WIDE_LITERAL(value) YIME_WIDE_LITERAL_INNER(value)
