"use strict";
// Toggle all-day time inputs and confirm destructive actions.
(function () {
  const allDay = document.querySelector('[data-calendar-all-day]');
  const timeFields = document.querySelector('[data-calendar-time-fields]');
  if (allDay && timeFields) {
    const update = () => {
      timeFields.hidden = allDay.checked;
      timeFields.querySelectorAll('input').forEach((input) => {
        input.disabled = allDay.checked;
        input.required = !allDay.checked;
      });
    };
    allDay.addEventListener('change', update);
    update();
  }
  document.querySelectorAll('[data-calendar-confirm-delete]').forEach((form) => {
    form.addEventListener('submit', (event) => {
      if (!window.confirm('Удалить событие? Восстановить его будет нельзя.')) {
        event.preventDefault();
      }
    });
  });
})();
