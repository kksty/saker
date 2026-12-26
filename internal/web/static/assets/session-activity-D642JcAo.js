import{c as t}from"./main-DqyideKC.js";
/**
 * @license lucide-react v0.513.0 - ISC
 *
 * This source code is licensed under the ISC license.
 * See the LICENSE file in the root directory of this source tree.
 */const e=t("maximize-2",[["path",{d:"M15 3h6v6",key:"1q9fwt"}],["path",{d:"m21 3-7 7",key:"1l2asr"}],["path",{d:"m3 21 7-7",key:"tjx5ai"}],["path",{d:"M9 21H3v-6",key:"wtvkvv"}]]);function a(t){switch(t){case"active":return"子会话仍活动";case"ended":return"子会话已结束";case"unknown":return"子会话观测未知";default:return""}}function n(t){return t.session_activity?"active"===t.session_activity?1:0:t.native_subagent_active??0}export{e as M,n as h,a as s};
